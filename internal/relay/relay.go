// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Package relay implements the rendezvous server.
//
// The relay's only job is to introduce two peers that know the same room code
// and then splice their message streams. It cannot read anything the peers
// exchange because every frame is sealed with a key derived from the SPAKE2
// handshake, which the relay never sees.
//
// This is deliberately the same shape as croc's relay, because croc's relay is
// proven to work from the target containers (outbound WebSocket/TCP only).
//
// Robustness: every connection runs WebSocket-level keepalive (see package
// wsconn), so a session whose path dies silently — NAT mapping expired,
// transparent proxy dropped the flow — is torn down within IdleTimeout instead
// of hanging forever. A peer that dies *while parked* (waiting for its
// partner) is handled without any socket probing: when the same code+role
// reconnects, the newcomer evicts the stale waiter ("last writer wins"). The
// room code is the only credential the protocol has, so whoever presents it
// is entitled to the slot; a client that redials is by definition fresher
// than whatever it replaces. Bytes sent by a parked client before its partner
// arrives are legitimate (the handshake may start early) and simply sit in
// the socket buffer until the splice picks them up — nothing here reads them.
package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
	"github.com/muzimu217/container-mesh/internal/wsconn"
)

// Config controls relay behaviour.
type Config struct {
	// Addr is the listen address, e.g. ":8080".
	Addr string
	// Path is the WebSocket endpoint path (default "/ws").
	Path string
	// PairTimeout bounds how long the first peer waits for its partner.
	PairTimeout time.Duration
	// MaxRooms caps concurrent rooms to bound memory.
	MaxRooms int
	// MaxMessageBytes is the per-message ceiling.
	MaxMessageBytes int64
	// PingPeriod is how often the relay pings each client (0 = default).
	PingPeriod time.Duration
	// IdleTimeout closes a client connection with no inbound traffic —
	// including keepalive pongs — for this long (0 = default).
	IdleTimeout time.Duration
	// MaxConnsPerIP caps concurrent connections from one source IP. It bounds
	// room-squatting and connection floods from a single host (0 = default).
	MaxConnsPerIP int
	// ConnectRatePerMin limits new connections per source IP per minute
	// (0 = default).
	ConnectRatePerMin int
	// TrustedProxies lists CIDRs whose X-Forwarded-For / X-Real-IP headers are
	// believed. Empty means "trust nobody": the client address is always taken
	// from the socket.
	//
	// This matters because those headers are attacker-controlled. A relay that
	// honours them unconditionally lets any client claim a fresh identity per
	// request, which defeats the per-IP limits entirely (measured: 60/60
	// requests through with forged headers versus 5/60 without).
	TrustedProxies []string
	// LimiterSweepInterval bounds how often idle limiter entries are dropped
	// (0 = default). Without it the map grows once per distinct claimed
	// address, which is a remotely triggerable memory leak.
	LimiterSweepInterval time.Duration
	// TLSCert and TLSKey are paths to a certificate and key. When both are
	// set the relay serves HTTPS/WSS directly, which lets it own port 443
	// without a reverse proxy in front.
	//
	// This matters for the deployment that motivated it: a container behind a
	// restrictive egress policy can usually reach 443 and almost nothing else,
	// so terminating TLS here removes both a port requirement and a hop.
	TLSCert string
	TLSKey  string
	// PanelToken enables the visualization panel's data surface when set.
	// Empty means the panel is off: /panel and /api/mesh are not even
	// mounted, so an operator who did not ask for a panel cannot leak the
	// roster by running a discovery node on a public port.
	PanelToken string
	// PanelPassword enables the panel's browser login gate when set together
	// with PanelToken (and discovery): POST /api/login and POST /api/logout
	// are mounted, and GET /api/mesh accepts the login's session cookie in
	// addition to the X-Panel-Token header. Empty keeps the token-only gate
	// byte for byte: the login routes do not exist (an honest 404) and the
	// header is the only credential. The value comes from a file the
	// operator points at (--panel-password-file), never from the command
	// line or the environment — both are readable by every local process.
	PanelPassword string
	// WebRoot is the directory of the Web UI layer on disk (index.html,
	// panel-lite.html, assets/). Empty means "no Web layer installed":
	// /panel answers an honest 404 JSON while /api/mesh works unchanged.
	// The binary embeds no frontend (PM-1) — the interface is an optional
	// display layer served from this directory, re-opened per request so a
	// late install needs no restart. SetWebRoot changes it at runtime.
	WebRoot string
	// AnchorDeviceID is the discovery node's own device ID, so the panel
	// can mark the anchor's row.
	AnchorDeviceID identity.DeviceID
	// Logger receives structured events.
	Logger *slog.Logger
}

// DefaultConfig returns a usable configuration.
func DefaultConfig() Config {
	l := wsconn.DefaultLiveness()
	return Config{
		Addr:                 ":8080",
		Path:                 "/ws",
		PairTimeout:          10 * time.Minute,
		MaxRooms:             1024,
		MaxMessageBytes:      16 << 20,
		PingPeriod:           l.PingEvery,
		IdleTimeout:          l.IdleTimeout,
		MaxConnsPerIP:        16,
		ConnectRatePerMin:    120,
		LimiterSweepInterval: time.Minute,
	}
}

// Server is the rendezvous HTTP server.
type Server struct {
	cfg Config
	log *slog.Logger

	mu    sync.Mutex
	rooms map[string]*room
	// contested tracks rooms where peers are evicting each other in lockstep.
	// It lives on the Server because a room entry is deleted as soon as two
	// peers pair, which is exactly when the race repeats.
	contested map[string]contestState

	// Mesh discovery (nil until EnableDiscovery). discoMembers and disco are
	// swapped together by SetMeshMembers so authentication and enforcement
	// always consult the same list.
	disco        *discovery.Node
	discoMembers *identity.MemberList
	discoStop    chan struct{}
	// panelToken protects the panel's data surface (GET /api/mesh). Empty
	// means the panel data stays closed: a node that was not explicitly
	// given a token must not leak its roster to whoever finds the port.
	panelToken string
	// panelPassword is the panel's browser-login password (read from
	// --panel-password-file). Empty means no login gate: POST /api/login
	// and POST /api/logout are not mounted and the session table is never
	// consulted. Read PER REQUEST under s.mu like every other panel field.
	panelPassword string
	// panelSessions maps a login session id (crypto/rand 24-byte hex) to
	// its expiry instant. Purely in-memory: a process restart invalidates
	// every session, and the browser must sign in again — an accepted
	// trade-off, documented in the flag text. Guarded by s.mu; swept by
	// StartMaintenance; capped at maxPanelSessions entries.
	panelSessions map[string]time.Time
	// panelSessionIPs maps the same session id to the clientIP it was
	// issued to. A logout request may carry no cookie at all (a dropped or
	// already-expired cookie must not make logout a no-op), and then the
	// source IP is the only channel left to find the sessions to kill —
	// the same address the login charged its failed attempts to. Guarded
	// by s.mu; every panelSessions delete removes the matching entry here
	// and vice versa, so the two maps never disagree.
	panelSessionIPs map[string]string
	// webRoot is the Web UI layer's directory on disk; empty means "not
	// installed" and /panel answers an honest 404 JSON. Read PER REQUEST
	// under s.mu, so a Web layer installed after the anchor started takes
	// effect without a restart (TWO-LAYER-INSTALL §①.3).
	webRoot string
	// anchorDeviceID marks the discovery node's own row in the panel.
	anchorDeviceID identity.DeviceID
	// probeDev is the anchor's own member identity, installed by
	// SetProbeDevice (probe_api.go). It is the dialing end of the panel's
	// on-demand probe: without it POST /api/probe refuses to run, because
	// a direct-link dial must present a member certificate and the panel
	// token is not one. Read PER REQUEST under s.mu like every other panel
	// field.
	probeDev *identity.Device
	// networkName is the panel's operator-set top-bar label; empty keeps
	// the account-ID label. Read under s.mu like every other panel field.
	networkName string
	// enrollHook is the credential enrollment handler. Nil means the node
	// does not admit devices under a team credential, and the route is not
	// even mounted.
	enrollHook func(discovery.EnrollRequest) discovery.EnrollResponse
	// streams tracks live members-stream connections per device, so an
	// operator (or a test) can force a member to reconnect.
	streams map[identity.DeviceID]map[*wsconn.Conn]struct{}
	// ready is closed once the HTTP listener is bound and accepting.
	// Announce-goroutines gate their first fire on it: announcing before
	// the socket accepts races the listener and loses (connection
	// refused) — netns-probe rounds 10/11 measured that race at 6–86%
	// refusal rates across two commits.
	ready     chan struct{}
	readyOnce sync.Once

	limiter *ipLimiter
	// apiReads and apiFails are the panel read API's per-IP budgets
	// (/api/mesh and /api/probe, see panel.go): generous for
	// token-carrying reads, strict for failed token attempts. They are
	// separate instances of the same limiter because one per-IP bucket
	// cannot hold two budgets an order of magnitude apart, and sharing the
	// /ws bucket would let panel polling displace pairing connections.
	apiReads *ipLimiter
	apiFails *ipLimiter

	// Lifecycle of the HTTP serving stack. srvMu guards the three fields
	// below. httpSrv is whatever HTTP server the relay is serving on —
	// registered by HTTPServer(), which ListenAndServe also calls — so
	// Shutdown reaches the listener whether the caller started the relay
	// through ListenAndServe or serves the HTTPServer() handle itself (as
	// tests do).
	srvMu       sync.Mutex
	httpSrv     *http.Server
	shutdownReq bool
	// maintStop stops the StartMaintenance loop; nil while it is not running.
	maintStop chan struct{}
	// live tracks every upgraded pairing WebSocket so Shutdown can close it.
	// http.Server.Shutdown never sees hijacked sockets, so without this
	// registry a graceful stop would close the listener yet leave every
	// parked or paired room socket open until the process exits.
	// Members-stream sockets are already tracked per device in s.streams
	// (mesh.go) and closed through the same Shutdown path. Guarded by s.mu.
	live map[*wsconn.Conn]struct{}

	// Stats. These are counters rather than derived values because the room
	// map is not a census of activity: an entry is deleted the moment two
	// peers pair, so len(rooms) counts peers still waiting, not sessions
	// running. A dashboard that reported it as "connections" would show zero
	// during exactly the traffic it exists to display.
	startedAt       time.Time
	activeSessions  atomic.Int64
	bytesRelayed    atomic.Int64
	messagesRelayed atomic.Int64
	// readBufferGrowths counts the times a forward loop had to grow its
	// read buffer. A healthy relay keeps this at zero after the first
	// oversized message: the loop adopts the grown buffer instead of
	// starting the growth chain over for every message.
	readBufferGrowths atomic.Int64
}

// contestState records recent take-overs for one room label.
type contestState struct {
	evictions int
	until     time.Time
}

// waiter is one peer parked in a room waiting for its partner.
//
// Nothing reads the socket while parked. That is deliberate: gorilla latches
// the first read error and panics after a bounded number of retries, so any
// "probe by reading with a deadline" scheme eventually crashes the relay (both
// variants were observed doing exactly that in a real deployment). Liveness is
// handled by the transport instead — the WebSocket ping ticker closes a
// connection whose pongs stop arriving, and the splice's first read then sees
// the failure immediately. Bytes a client sends before pairing are not lost:
// they sit in the TCP/socket buffer and the splice reads them as soon as it
// starts.
type waiter struct {
	conn *wsconn.Conn
	// paired receives the partner's waiter exactly once.
	paired chan *waiter
	// done is closed when the splice for this connection has finished.
	done chan struct{}
	// evicted is closed when a newer connection with the same role takes the
	// slot; the older waiter gives up instead of being spliced.
	evicted   chan struct{}
	evictOnce sync.Once
	// closed is closed once the transport reports the socket is gone.
	closed chan struct{}
}

func (w *waiter) markEvicted() { w.evictOnce.Do(func() { close(w.evicted) }) }

type room struct {
	id    string
	roles map[string]*waiter
}

// maxEvictionsPerRoom is how many take-overs a room tolerates before it starts
// refusing new connections for a moment. Two well-behaved peers need at most a
// couple (one per real reconnect); a higher count means the sides are racing.
const maxEvictionsPerRoom = 4

// contestedWindow is how long a room refuses take-overs after the budget is
// exhausted. Long enough for the clients' backoff to spread out.
const contestedWindow = 5 * time.Second

// New creates a relay server.
func New(cfg Config) *Server {
	def := DefaultConfig()
	if cfg.Addr == "" {
		cfg.Addr = def.Addr
	}
	if cfg.Path == "" {
		cfg.Path = def.Path
	}
	if cfg.PairTimeout == 0 {
		cfg.PairTimeout = def.PairTimeout
	}
	if cfg.MaxRooms == 0 {
		cfg.MaxRooms = def.MaxRooms
	}
	if cfg.MaxMessageBytes == 0 {
		cfg.MaxMessageBytes = def.MaxMessageBytes
	}
	if cfg.PingPeriod == 0 {
		cfg.PingPeriod = def.PingPeriod
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = def.IdleTimeout
	}
	if cfg.MaxConnsPerIP == 0 {
		cfg.MaxConnsPerIP = def.MaxConnsPerIP
	}
	if cfg.ConnectRatePerMin == 0 {
		cfg.ConnectRatePerMin = def.ConnectRatePerMin
	}
	if cfg.LimiterSweepInterval == 0 {
		cfg.LimiterSweepInterval = def.LimiterSweepInterval
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	srv := &Server{
		cfg:             cfg,
		log:             cfg.Logger,
		panelToken:      cfg.PanelToken,
		panelPassword:   cfg.PanelPassword,
		panelSessions:   make(map[string]time.Time),
		panelSessionIPs: make(map[string]string),
		webRoot:         cfg.WebRoot,
		anchorDeviceID:  cfg.AnchorDeviceID,
		rooms:           make(map[string]*room),
		contested:       make(map[string]contestState),
		limiter:         newIPLimiter(cfg.ConnectRatePerMin, cfg.MaxConnsPerIP),
		apiReads:        newIPLimiter(apiReadsPerMin, apiReadsInflight),
		apiFails:        newIPLimiter(apiFailedTokensPerMin, apiReadsInflight),
		startedAt:       time.Now(),
		ready:           make(chan struct{}),
		streams:         make(map[identity.DeviceID]map[*wsconn.Conn]struct{}),
		live:            make(map[*wsconn.Conn]struct{}),
	}
	// ONE trust decision for every limiter on the server: forwarded headers
	// are believed only from these CIDRs, and all budgets must key on the
	// same client address — a proxy list that reached the panel API but not
	// pairing (or the reverse) would give one request two different
	// answers. A malformed entry leaves every limiter trusting nobody
	// (socket address authoritative), logged once.
	if err := srv.limiter.setTrustedProxies(cfg.TrustedProxies); err != nil {
		srv.log.Warn("relay: bad trusted proxy entry ignored; ws/mesh and panel api limiters will trust nobody", "err", err)
	} else {
		// The panel limiters share the pairing limiter's trust decision;
		// the list was already validated, so these cannot fail.
		_ = srv.apiReads.setTrustedProxies(cfg.TrustedProxies)
		_ = srv.apiFails.setTrustedProxies(cfg.TrustedProxies)
	}
	return srv
}

// Handler returns the HTTP mux for the relay.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(s.cfg.Path, s.handleWS)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "ok")
	})
	// /status is JSON for machines, /dashboard is the page for humans. Both are
	// read-only and expose no room labels, addresses or codes.
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/dashboard", s.handleDashboard)
	// Mesh discovery routes exist only when discovery is enabled; when they
	// are not, /mesh/* 404s like any unknown path.
	if s.disco != nil {
		s.meshSnapshotMux(mux)
		// The panel: a static shell plus a token-protected data endpoint.
		if s.panelToken != "" {
			// "/panel" is an exact pattern in net/http's mux, so the built
			// app's own asset requests (/panel/assets/*.js) would fall
			// through to the catch-all and 404 — the page would load and
			// render nothing. Register the subtree too.
			mux.HandleFunc("/panel", s.handleCockpit)
			mux.HandleFunc("/panel/", s.handleCockpit)
			mux.HandleFunc("/panel-lite", s.handlePanelLite)
			mux.HandleFunc("/api/mesh", s.handleAPIMesh)
			// The on-demand probe rides the panel's gate (same token, same
			// header rule): a node without a panel has no probe either.
			mux.HandleFunc("/api/probe", s.handleAPIProbe)
			// The browser login gate exists only when the operator
			// configured a password: without it the routes are simply not
			// there (an honest 404), and the X-Panel-Token header is the
			// only credential. With it, --panel implies a non-empty
			// panelToken (resolvePanelTokenFrom generates one when nothing
			// was supplied), so the gate and the token-only channel always
			// coexist.
			if s.panelPassword != "" {
				mux.HandleFunc("/api/login", s.handleAPILogin)
				mux.HandleFunc("/api/logout", s.handleAPILogout)
			}
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "container-mesh relay\nendpoint: %s?room=<code>&role=A|B\nstatus:   /status\ndashboard: /dashboard\n", s.cfg.Path)
	})
	// The panel's room switcher (钥匙串): one panel page holds keys for
	// several rooms, so a panel served by anchor A reads anchor B's /api/*
	// cross-origin. The CORS surface is exactly that scope — the /api/
	// prefix — and nothing else: the WS handshake, /mesh/* registration and
	// /dashboard never answer cross-origin. A fixed "*" grants nothing a
	// stolen token could not fetch directly, because every /api route is
	// token-gated; CORS only decides whether an entitled browser page may
	// READ the answer. The 401 refusal carries the header too, so the
	// panel can show "钥匙未被接受" instead of a bare network error.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", "*")
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "X-Panel-Token, Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			if r.Method == http.MethodOptions {
				// The preflight never carries credentials, so it is answered
				// here, before the token gate could refuse it.
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// HTTPServer builds an *http.Server so tests can start it on a random port.
// The built server is also recorded on the relay, so Shutdown stops it no
// matter whether serving started via ListenAndServe or via this handle.
func (s *Server) HTTPServer() *http.Server {
	hs := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.srvMu.Lock()
	s.httpSrv = hs
	s.srvMu.Unlock()
	return hs
}

// ListenAndServe runs the relay until the process exits or Shutdown is
// called. When TLSCert and TLSKey are configured it serves WSS directly, so
// a client can use wss://host/ws with no reverse proxy in between.
//
// A graceful stop makes it return nil rather than http.ErrServerClosed, so a
// signal-driven caller exits 0 without special-casing the error.
func (s *Server) ListenAndServe() error {
	s.StartMaintenance()
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	// Register the HTTP server before the shutdown check so a signal racing
	// this window is still able to stop the listener below.
	hs := s.HTTPServer()
	if s.isShutdown() {
		// A stop arrived before (or while) the socket bound: end cleanly
		// instead of serving a server whose stop signal is already spent.
		_ = ln.Close()
		return nil
	}
	// The socket is bound and accepting: announce-goroutines gated on
	// Ready() may start firing (the first self-announce used to race this
	// moment and lose, logging a spurious connection-refused on every
	// clean start — netns-probe rounds 10/11 measured 6%→86% refusal rates
	// across two commits for exactly this race).
	s.markReady()
	if s.cfg.TLSCert != "" && s.cfg.TLSKey != "" {
		s.log.Info("relay listening (TLS)", "addr", s.cfg.Addr, "path", s.cfg.Path)
		err = hs.ServeTLS(ln, s.cfg.TLSCert, s.cfg.TLSKey)
	} else {
		s.log.Info("relay listening", "addr", s.cfg.Addr, "path", s.cfg.Path)
		err = hs.Serve(ln)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// isShutdown reports whether Shutdown has been called on this relay.
func (s *Server) isShutdown() bool {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	return s.shutdownReq
}

// Shutdown gracefully stops the relay.
//
// It closes the HTTP listener, waits for plain HTTP handlers to finish
// (bounded by ctx), then closes every upgraded WebSocket — pairing rooms and
// members streams alike — because net/http never sees hijacked sockets and
// would otherwise leave them open past the stop. It returns once the client
// sockets have actually dropped (still bounded by ctx), so the port can be
// rebound immediately afterwards and a restarting process finds it free.
//
// Calling Shutdown on a relay that never served is a no-op returning nil —
// but it still arms the shutdown flag, so a ListenAndServe racing a very
// early signal stops instead of serving a server nobody can stop.
func (s *Server) Shutdown(ctx context.Context) error {
	s.srvMu.Lock()
	s.shutdownReq = true
	hs := s.httpSrv
	if s.maintStop != nil {
		close(s.maintStop)
		s.maintStop = nil
	}
	s.srvMu.Unlock()

	// Stop the discovery sweep loop. Idempotent (StopDiscovery nils its
	// channel after closing) and a no-op when discovery was never enabled.
	s.StopDiscovery()

	if hs == nil {
		return nil
	}
	err := hs.Shutdown(ctx)

	// Close what net/http cannot see: every hijacked socket. Pairing conns
	// are in the s.live registry, members streams in s.streams. Closing each
	// one makes its handler unwind through its Closed() channel — parked
	// peers free their rooms, splices tear down, snapshot pushes stop.
	s.closeHijacked()
	// THE WINDOW, opened on purpose (tests only).
	//
	// closeHijacked closed what the relay KNEW about its sockets. A
	// connection that hijacks its socket NOW is not in that set, and
	// nothing else will close it — which is why handleWS refuses
	// connections once the relay is stopping, and why trackConn closes a
	// socket that registers too late.
	s.waitConnsGone(ctx)
	return err
}

// trackConn registers an upgraded pairing WebSocket in the shutdown
// registry. The entry is dropped when the socket is gone, which also lets
// Shutdown wait for live sockets to actually disappear.
//
// A socket that arrives AFTER the shutdown has begun is CLOSED instead
// of registered.
//
// The reason is the ORDER inside Shutdown: it stops the listener, waits
// for the plain HTTP handlers, and THEN closes what is in s.live. A
// handler that has already hijacked its socket is no longer in
// net/http's view — so net/http does not wait for it — and the only
// thing that closes it is s.closeHijacked, which runs later.
//
// So a connection that hijacks its socket in between is in a hole: it is
// not in s.live when closeHijacked looks, and nothing closes it
// afterwards. The socket survives the shutdown, and waitConnsGone then
// waits for a connection that will never go away — so the SHUTDOWN
// ITSELF hangs until its context expires.
//
// Not a hypothetical: an external tester measured it on a 2-core
// container under -race (the socket was never closed, and the shutdown
// reported "context deadline exceeded").
//
// So the check is here, at the point where a socket becomes the
// server's responsibility: a relay that is stopping closes it at once
// instead of adopting a socket it will not be able to close.
func (s *Server) trackConn(c *wsconn.Conn) {
	if s.isShutdown() {
		// The relay is stopping: this socket arrived too late to be
		// closed by closeHijacked, so close it here.
		_ = c.Close()
		return
	}
	s.mu.Lock()
	s.live[c] = struct{}{}
	s.mu.Unlock()
	go func() {
		<-c.Closed()
		s.mu.Lock()
		delete(s.live, c)
		s.mu.Unlock()
	}()
}

// closeHijacked closes every tracked client socket: the pairing registry
// plus all members streams (whatever device they belong to).
func (s *Server) closeHijacked() {
	s.mu.Lock()
	conns := make([]*wsconn.Conn, 0, len(s.live))
	for c := range s.live {
		conns = append(conns, c)
	}
	for _, m := range s.streams {
		for c := range m {
			conns = append(conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// waitConnsGone returns once every tracked socket has dropped (its handler
// removed it), or when ctx expires.
func (s *Server) waitConnsGone(ctx context.Context) {
	t := time.NewTicker(2 * time.Millisecond)
	defer t.Stop()
	for {
		s.mu.Lock()
		n := len(s.live)
		for _, m := range s.streams {
			n += len(m)
		}
		s.mu.Unlock()
		if n == 0 || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// markReady closes the readiness signal exactly once (called from
// ListenAndServe after a successful bind).
func (s *Server) markReady() {
	s.readyOnce.Do(func() { close(s.ready) })
}

// Ready reports when the HTTP listener is bound and accepting. Announce
// goroutines gate their first fire on this signal.
func (s *Server) Ready() <-chan struct{} { return s.ready }

// StartMaintenance begins periodic cleanup of limiter and contest state.
//
// It must run in production: without it the limiter map grows once per distinct
// client address seen and never shrinks, which a remote client can drive by
// opening connections from many addresses (or, before the trusted-proxy fix,
// by forging a new address per request).
//
// It is idempotent — a second call while the loop runs spawns nothing — and
// Shutdown stops the loop.
func (s *Server) StartMaintenance() {
	s.srvMu.Lock()
	if s.maintStop != nil || s.shutdownReq {
		// Already running, or the relay has been told to stop: another loop
		// would only leak a ticker past Shutdown.
		s.srvMu.Unlock()
		return
	}
	stop := make(chan struct{})
	s.maintStop = stop
	s.srvMu.Unlock()
	interval := s.cfg.LimiterSweepInterval
	if interval <= 0 {
		interval = time.Minute
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				// Keep entries for a few intervals so an active client is never
				// forgotten mid-burst.
				s.limiter.sweep(4 * interval)
				s.apiReads.sweep(4 * interval)
				s.apiFails.sweep(4 * interval)
				s.sweepPanelSessions()
				s.sweepContested()
			case <-stop:
				return
			}
		}
	}()
}

// sweepContested drops expired contest records so the map cannot grow without
// bound on a long-running relay. Called opportunistically from handleWS.
func (s *Server) sweepContested() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for room, st := range s.contested {
		if st.evictions == 0 && now.After(st.until) {
			delete(s.contested, room)
		}
	}
}

func (s *Server) liveness() wsconn.Liveness {
	return wsconn.Liveness{PingEvery: s.cfg.PingPeriod, IdleTimeout: s.cfg.IdleTimeout}
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	// A RELAY THAT IS STOPPING MUST NOT ADMIT ANY MORE CONNECTIONS.
	//
	// The order in Shutdown is: stop the listener, wait for the plain
	// HTTP handlers, then close the hijacked sockets. A handler that
	// has already HIJACKED its socket is no longer in net/http's view —
	// so net/http does not wait for it and does not close it — and the
	// only thing that closes it is s.closeHijacked, which runs LATER.
	//
	// So a connection that upgrades in between lands in a hole: it is
	// not in s.live when closeHijacked looks, and nothing closes it
	// afterwards. The socket survives the shutdown — and because
	// waitConnsGone then waits for a connection that will never go
	// away, the SHUTDOWN ITSELF HANGS until its context expires.
	//
	// That is not a hypothetical: an external tester measured it on a
	// 2-core container under -race (3/3 in isolation) — the socket was
	// never closed, and the shutdown reported "context deadline
	// exceeded".
	//
	// So the check belongs HERE, at the top of the handler, before the
	// upgrade: a relay that is stopping refuses the connection instead
	// of adopting a socket it will not be able to close.
	if s.isShutdown() {
		s.log.Warn("refusing a connection: the relay is shutting down")
		http.Error(w, "this relay is shutting down", http.StatusServiceUnavailable)
		return
	}

	roomID := r.URL.Query().Get("room")
	role := r.URL.Query().Get("role")
	if roomID == "" {
		http.Error(w, "missing room", http.StatusBadRequest)
		return
	}
	if role != "A" && role != "B" {
		http.Error(w, "role must be A or B", http.StatusBadRequest)
		return
	}

	s.sweepContested()

	ip := s.limiter.clientIP(r)
	if ok, why := s.limiter.acquireWhy(ip); !ok {
		// The relay is unauthenticated by design (the room label is not a
		// credential), so per-IP budgets are the only thing standing between a
		// single host and a room-exhaustion or squatting flood. The body
		// distinguishes the budget (C-6): "too many connections" is the
		// in-flight cap, "too many requests" the token bucket.
		body, logWhy := "too many requests", whyRate
		if why == whyConcurrency {
			body, logWhy = "too many connections", whyConcurrency
		}
		s.log.Warn("rate limited", "ip", ip, "room", redactRoom(roomID), "why", logWhy)
		http.Error(w, body, http.StatusTooManyRequests)
		return
	}
	defer s.limiter.release(ip)

	c, err := wsconn.Upgrade(w, r)
	if err != nil {
		s.log.Warn("upgrade failed", "err", err)
		return
	}
	// The socket is hijacked: track it so Shutdown can close it (net/http
	// never sees hijacked connections again).
	s.trackConn(c)
	c.EnableLiveness(s.liveness())

	partner, self, err := s.join(r.Context(), roomID, role, c)
	if err != nil {
		_ = c.Close()
		s.log.Warn("join failed", "room", redactRoom(roomID), "role", role, "err", err)
		return
	}
	if partner == nil {
		// This peer was the one already waiting; join returned after the
		// splice finished, so there is nothing left to do.
		return
	}
	s.log.Info("paired", "room", redactRoom(roomID), "role", role, "remote", c.RemoteAddr())

	// Exactly one side runs the splice: the peer that completed the room.
	// Anything the parked probe captured from either side is replayed first,
	// so a client that spoke before its partner arrived is not dropped.
	s.splice(roomID, c, partner.conn)
	close(self.done)
}

// join parks the peer until its partner arrives.
//
// A newer connection with the same room+role replaces the parked one
// (last-writer-wins). That is what makes client reconnects recover: a fresh
// dial is by definition more useful than whatever is stuck in the slot, and a
// parked waiter that is actually dead costs nothing to replace.
//
// It returns (partner, self, nil) when the room is now complete, or
// (nil, self, nil) if this peer is the first one and is still waiting.
func (s *Server) join(ctx context.Context, roomID, role string, c *wsconn.Conn) (*waiter, *waiter, error) {
	w := &waiter{
		conn:    c,
		paired:  make(chan *waiter, 1),
		done:    make(chan struct{}),
		evicted: make(chan struct{}),
		closed:  make(chan struct{}),
	}
	other := "B"
	if role == "B" {
		other = "A"
	}

	var partner *waiter
	for {
		s.mu.Lock()
		rm, ok := s.rooms[roomID]
		if !ok {
			if len(s.rooms) >= s.cfg.MaxRooms {
				s.mu.Unlock()
				return nil, nil, errors.New("relay at capacity")
			}
			rm = &room{id: roomID, roles: make(map[string]*waiter, 2)}
			s.rooms[roomID] = rm
		}
		if old, taken := rm.roles[role]; taken {
			// Mutual eviction guard. Two peers that redial on similar timers
			// can displace each other indefinitely: A arrives, kicks B; B
			// redials, kicks A; repeat. Once a room has seen too many
			// take-overs, refuse new arrivals for a short window so both
			// clients back off and their retries decorrelate. Without this the
			// room never converges (observed as two sides retrying forever
			// against a healthy relay).
			st := s.contested[roomID]
			if time.Now().Before(st.until) {
				s.mu.Unlock()
				s.log.Warn("room contested; refusing take-over",
					"room", redactRoom(roomID), "role", role, "evictions", st.evictions)
				return nil, nil, errors.New("room is contested; retry after backoff")
			}
			st.evictions++
			if st.evictions >= maxEvictionsPerRoom {
				st.until = time.Now().Add(contestedWindow)
				st.evictions = 0
			}
			s.contested[roomID] = st

			delete(rm.roles, role)
			if len(rm.roles) == 0 {
				delete(s.rooms, roomID)
			}
			s.mu.Unlock()
			s.log.Info("replacing parked peer", "room", redactRoom(roomID), "role", role)
			old.markEvicted()
			_ = old.conn.Close()
			continue
		}
		rm.roles[role] = w
		partner = rm.roles[other]
		if partner != nil {
			delete(s.rooms, roomID)
		}
		s.mu.Unlock()
		break
	}

	if partner != nil {
		partner.paired <- w
		return partner, w, nil
	}

	// Watch the socket without consuming its data: when the transport gives up
	// on the connection (pongs stopped arriving), free the room slot instead
	// of holding it until PairTimeout. The wait itself does not read, so the
	// peer's pre-pairing bytes stay in the buffer for the splice.
	go func() {
		<-c.Closed()
		close(w.closed)
	}()

	timer := time.NewTimer(s.cfg.PairTimeout)
	defer timer.Stop()

	select {
	case arriving := <-w.paired:
		// The arriving peer owns the splice. Wait on *its* done channel: when
		// the splice ends it closes that channel, which releases us. Waiting on
		// our own would deadlock because only the splice owner closes it.
		<-arriving.done
		return nil, w, nil
	case <-w.evicted:
		return nil, nil, errors.New("replaced by a newer connection with the same role")
	case <-w.closed:
		s.removeWaiter(roomID, role, w)
		return nil, nil, errors.New("connection closed while waiting for partner")
	case <-timer.C:
		s.removeWaiter(roomID, role, w)
		return nil, nil, fmt.Errorf("timed out after %s waiting for the other peer", s.cfg.PairTimeout)
	case <-ctx.Done():
		s.removeWaiter(roomID, role, w)
		return nil, nil, ctx.Err()
	}
}

// redactRoom shortens a room label for logs. Room labels are derived from the
// shared code (see secure.RoomID); they are not the code itself, but a short
// prefix is enough to correlate log lines and keeps the full label out of
// access logs and log aggregators.
func redactRoom(room string) string {
	const keep = 8
	if len(room) <= keep {
		return room
	}
	return room[:keep] + "…"
}

// removeWaiter drops a parked peer from its room, deleting the room when it
// becomes empty.
func (s *Server) removeWaiter(roomID, role string, w *waiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.rooms[roomID]
	if !ok {
		return
	}
	if cur.roles[role] == w {
		delete(cur.roles, role)
	}
	if len(cur.roles) == 0 {
		delete(s.rooms, roomID)
	}
}

// splice copies messages between the two peers until either side closes.
//
// The relay is a dumb pipe: it does not parse, buffer or reorder.
func (s *Server) splice(roomID string, a, b *wsconn.Conn) {
	s.activeSessions.Add(1)
	defer s.activeSessions.Add(-1)

	var once sync.Once
	shutdown := func(reason string) {
		once.Do(func() {
			s.log.Info("room closed", "room", redactRoom(roomID), "reason", reason)
			_ = a.Close()
			_ = b.Close()
		})
	}

	// forwarded counts messages actually delivered in each direction. It is
	// what distinguishes "the peer died before we ever spoke" (recoverable:
	// put the survivor back in the room) from "the session ran and then
	// ended" (not recoverable: the stream position is lost).
	var (
		forwardedMu sync.Mutex
		forwarded   [2]int
	)

	done := make(chan struct{}, 2)
	pump := func(src, dst *wsconn.Conn, dir string, idx int) {
		defer func() { done <- struct{}{} }()
		// One buffer per direction, threaded through RecvInto. The splice
		// pattern is recv->send->recv, so the bytes are dead once Send
		// returns and the buffer can be reused — this removes the
		// per-message allocation of Recv's ReadMessage path (measured: 157
		// KiB and 32 allocs per 32 KiB message before).
		//
		// dst.Send copies into gorilla's write buffer or writes straight
		// through, so aliasing the read buffer across the Send call is safe;
		// the buffer is only handed back to RecvInto after Send returns.
		buf := make([]byte, 64<<10)
		for {
			msg, err := src.RecvInto(buf)
			if err != nil {
				shutdown(dir + " recv: " + err.Error())
				return
			}
			// Adopt the buffer the read actually used. RecvInto grows its own
			// copy when the message does not fit, and returns that; the
			// caller's variable never saw the growth, so reading
			// "buf = buf[:cap(buf)]" from it kept handing back the original
			// 64 KiB slice. Every message larger than that then re-allocated
			// and re-copied 64, 128, 256 and 512 KiB, which measured as
			// makeslicecopy at 23.73% of the relay's CPU.
			if cap(msg) > cap(buf) {
				s.readBufferGrowths.Add(1)
			}
			buf = msg[:cap(msg)]
			if int64(len(msg)) > s.cfg.MaxMessageBytes {
				shutdown(dir + " message too large")
				return
			}
			if err := dst.Send(msg); err != nil {
				shutdown(dir + " send: " + err.Error())
				return
			}
			forwardedMu.Lock()
			forwarded[idx]++
			forwardedMu.Unlock()
			s.messagesRelayed.Add(1)
			s.bytesRelayed.Add(int64(len(msg)))
		}
	}

	go pump(a, b, "A->B", 0)
	pump(b, a, "B->A", 1)
	<-done
	shutdown("pump finished")

	forwardedMu.Lock()
	total := forwarded[0] + forwarded[1]
	forwardedMu.Unlock()

	// A pairing that failed before a single byte moved means one side was
	// already gone when it was paired (a parked peer that died is invisible
	// until its slot is taken over). Both connections are now closed, so the
	// live side cannot be handed back as-is; the useful thing is to tell it to
	// retry immediately instead of waiting out its backoff, which the client
	// does on a normal close anyway.
	if total == 0 {
		s.log.Info("pairing produced no traffic; both sides closed",
			"room", redactRoom(roomID))
	}
}
