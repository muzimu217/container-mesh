// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// M5-26 期 1: STRIPED FILE TRANSFER OVER TWO DIRECT CONNECTIONS.
//
// A single QUIC connection carries one congestion window. On a lossy real
// WAN that window collapses and stays collapsed (measured: 0.14 MiB/s at
// 3% loss), while N independent connections each keep their own window and
// aggregate to ≈N× (bench_multi.go, N=8 ×7.34). This file stripes ONE
// file transfer across N connections — the sender's workers steal chunks
// from a shared cursor, the receiver writes each chunk at its offset and
// verifies the WHOLE file once every chunk has landed.
//
// 期 1 scope, on purpose narrow:
//   - N = 2, only when the sender asks for it (--aggregation 2). No auto
//     trigger, no N growth (期 2/3).
//   - DIRECT connections only (DialDirect). Aggregation across a relay
//     would need N trunk joins to gain anything — the trunk's sessions
//     share one join connection — so a relayed path is out of scope here
//     and the sender falls back to the single-stream SendFile, which
//     still uses the picker.
//   - An interrupted aggregation leaves the partial file for the M5-7
//     resume handshake. The stripe writes chunks OUT OF ORDER, so the
//     partial can have holes — and M5-7's prefix verification (the
//     resumed ack carries the prefix hash) rejects such a prefix and
//     restarts cleanly instead of resuming over zeros.
//   - A FRESH aggregation always starts clean: the receiver deletes any
//     stale partial for the name before the first chunk lands.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// KindFileAgg stripes one file transfer across several connections. The
// sender opens each connection with this kind; a peer that predates the
// kind refuses the hello (its kind list has no entry), which is exactly
// the signal the sender falls back on.
const KindFileAgg = "file-agg"

// aggMaxChunkSize caps one chunk. The sender picks the size; the receiver
// refuses anything bigger so a hostile header cannot make it buffer the
// whole file.
const aggMaxChunkSize = int64(8) << 20

// aggHeader opens every connection of one aggregated transfer. The FIRST
// connection's session creates the receiver-side ledger entry; the others
// attach to it. Every field except Force must match across connections —
// the transfer is ONE file, not two.
type aggHeader struct {
	TransferID string `json:"transfer_id"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	ChunkSize  int64  `json:"chunk_size"`
	Force      bool   `json:"force,omitempty"`
}

// aggChunkHeader precedes each chunk body: the index and the exact byte
// count (the last chunk is shorter). The offset follows from the index —
// it is sent anyway? No: it is derived, and a header that derived it
// would let a wrong index and a wrong offset disagree. The receiver
// computes the offset from the index and refuses a len that does not
// match the chunk it names.
type aggChunkHeader struct {
	Index int64 `json:"i"`
	Len   int64 `json:"len"`
}

// aggEndHeader marks "this worker will claim no more chunks". The Session
// contract has no half-close the receiver can wait for, so the end of a
// worker's stream is a LINE, and the receiver's chunk loop ends on it.
type aggEndHeader struct {
	End bool `json:"end"`
}

// validate checks the shape every connection must agree on. The rules on
// the NAME are receiveFile's (a .part suffix is the receiver's own
// bookkeeping), plus a digest shape check.
func (h aggHeader) validate() error {
	if h.TransferID == "" || len(h.TransferID) > 64 {
		return errors.New("mesh: agg header needs a transfer id")
	}
	if h.Name == "" || h.Size < 0 || len(h.SHA256) != sha256.Size*2 {
		return errors.New("mesh: bad agg header")
	}
	base := filepath.Base(h.Name)
	if base == "." || base == "/" || strings.Contains(base, "..") {
		return errors.New("mesh: bad agg file name")
	}
	if strings.HasSuffix(strings.ToLower(base), ".part") {
		return errors.New("mesh: refusing reserved suffix .part")
	}
	if h.ChunkSize <= 0 || h.ChunkSize > aggMaxChunkSize {
		return fmt.Errorf("mesh: agg chunk size %d outside 1..%d", h.ChunkSize, aggMaxChunkSize)
	}
	if h.Size == 0 {
		// An empty file has nothing to stripe; the single-stream path
		// owns it and a zero-chunk transfer would never complete.
		return errors.New("mesh: an empty file needs no aggregation")
	}
	if _, err := hex.DecodeString(h.SHA256); err != nil {
		return errors.New("mesh: bad agg digest")
	}
	return nil
}

// chunksOf is the chunk count a header implies.
func (h aggHeader) chunksOf() int64 {
	return (h.Size + h.ChunkSize - 1) / h.ChunkSize
}

// aggTransfer is the receiver-side state of ONE aggregated transfer. Both
// connections' sessions share it: each writes the chunks it receives at
// their offset, and whichever session completes the bitmap runs the
// single-pass verification and publishes.
type aggTransfer struct {
	header    aggHeader
	partPath  string
	final     string
	f         *os.File
	seen      []bool
	have      int64 // atomic: completed chunks
	active    int64 // atomic: sessions still serving
	finalErr  error
	verdict   string            // what a finished session answers: "done <sha>" or "err: …"
	from      identity.DeviceID // the first connection's peer (OnFile's "from")
	sessions  map[int64]int64   // per-CONNECTION chunk counts (G4)
	sessionID atomic.Int64
	perMu     sync.Mutex
	onFile    func(identity.DeviceID, string, FileHeader)
	mu        sync.Mutex
	once      sync.Once
	done      chan struct{} // closed by finalize
	abandonCh chan struct{} // closed when every session left without finishing
	finished  bool
}

// finalize runs the whole-file verification ONCE, whoever gets here last.
// Out-of-order chunks cannot feed an incremental hash, so the digest
// covers the assembled file from byte 0.
func (t *aggTransfer) finalize() {
	t.once.Do(func() {
		hash := sha256.New()
		_, err := io.Copy(hash, io.NewSectionReader(t.f, 0, t.header.Size))
		if err == nil && fmt.Sprintf("%x", hash.Sum(nil)) != t.header.SHA256 {
			err = errors.New("mesh: assembled file digest mismatch")
		}
		if err == nil {
			err = publishMeshNoClobber(t.partPath, t.final, t.header.Force)
		}
		if err != nil {
			t.finalErr = err
			t.verdict = fmt.Sprintf("err: %v", err)
		} else {
			t.verdict = "done " + t.header.SHA256
			t.finished = true
			if t.onFile != nil {
				t.onFile(t.from, t.final, FileHeader{
					Name:   t.header.Name,
					Size:   t.header.Size,
					SHA256: t.header.SHA256,
					Force:  t.header.Force,
				})
			}
		}
		close(t.done)
	})
}

// newSessionSlot reserves a per-connection slot. Both connections of one
// transfer come from the SAME device, so the slot — not the peer — is
// what tells the connections apart.
func (t *aggTransfer) newSessionSlot() int64 {
	id := t.sessionID.Add(1)
	t.perMu.Lock()
	t.sessions[id] = 0
	t.perMu.Unlock()
	return id
}

// record notes one landed chunk. A duplicate is refused: the sender never
// re-sends inside one transfer, and a repeated index would break the
// completion count.
func (t *aggTransfer) record(index, sessionID int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.seen[index] {
		return fmt.Errorf("mesh: duplicate agg chunk %d", index)
	}
	t.seen[index] = true
	t.perMu.Lock()
	t.sessions[sessionID]++
	t.perMu.Unlock()
	atomic.AddInt64(&t.have, 1)
	if atomic.LoadInt64(&t.have) == int64(len(t.seen)) {
		go t.finalize()
	}
	return nil
}

// waitVerdict blocks until the transfer finished or every session left.
// The empty string means "abandoned": nobody completed it.
func (t *aggTransfer) waitVerdict() string {
	select {
	case <-t.done:
		return t.verdict
	case <-t.abandoned():
		return ""
	}
}

func (t *aggTransfer) abandoned() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.abandonCh
}

// fileAggLedger holds the in-progress aggregated transfers of ONE
// listener. The listener creates it; direct sessions and relayed sessions
// of the same listener share it, because the connections of one transfer
// arrive as independent sessions.
type fileAggLedger struct {
	mu        sync.Mutex
	transfers map[string]*aggTransfer
	// names maps an in-flight transfer's file name to its id: one stripe
	// per name, so two senders cannot fight over the same .part.
	names map[string]string
}

func newAggLedger() *fileAggLedger {
	return &fileAggLedger{
		transfers: make(map[string]*aggTransfer),
		names:     make(map[string]string),
	}
}

// join attaches a session to the transfer named by the header, creating
// it on the first connection. A fresh transfer starts CLEAN: any stale
// partial for the name goes away before the fd exists, so an abandoned
// stripe cannot leak into a new one.
func (l *fileAggLedger) join(h aggHeader, inbox string, from identity.DeviceID, onFile func(identity.DeviceID, string, FileHeader)) (*aggTransfer, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if t, ok := l.transfers[h.TransferID]; ok {
		same := t.header.Name == h.Name && t.header.Size == h.Size &&
			t.header.SHA256 == h.SHA256 && t.header.ChunkSize == h.ChunkSize &&
			t.header.Force == h.Force
		if !same {
			return nil, errors.New("mesh: agg header does not match the open transfer")
		}
		return t, nil
	}
	// ONE stripe per name: a second transfer with a different id would
	// fight the first over the same .part file. Say so instead of letting
	// the raw create fail.
	if otherID, ok := l.names[h.Name]; ok {
		return nil, fmt.Errorf("mesh: another aggregated transfer (%s) is already writing %s", otherID, h.Name)
	}
	final := filepath.Join(inbox, filepath.Base(h.Name))
	partPath := final + ".part"
	// A stale partial (an abandoned stripe, or a single-stream attempt
	// that was interrupted) is not usable by a stripe: its holes are
	// invisible to a fresh ledger. Remove it.
	if err := os.Remove(partPath); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	t := &aggTransfer{
		header:   h,
		partPath: partPath,
		final:    final,
		f:        f,
		seen:     make([]bool, h.chunksOf()),
		sessions: make(map[int64]int64),
		from:     from,
		onFile:   onFile,
		done:     make(chan struct{}),
	}
	t.abandonCh = make(chan struct{})
	l.transfers[h.TransferID] = t
	l.names[h.Name] = h.TransferID
	return t, nil
}

// leave drops a finished-or-abandoned transfer from the ledger when its
// LAST session leaves. An abandoned transfer's partial file stays on
// disk: the M5-7 handshake owns what happens to it next. The FD, though,
// belongs to the ledger — an abandoned transfer that kept its descriptor
// open would leak one per interrupted stripe.
func (l *fileAggLedger) leave(id string) {
	l.mu.Lock()
	t, ok := l.transfers[id]
	l.mu.Unlock()
	if !ok {
		return
	}
	select {
	case <-t.done:
		l.mu.Lock()
		delete(l.transfers, id)
		delete(l.names, t.header.Name)
		l.mu.Unlock()
	default:
		if atomic.LoadInt64(&t.active) == 0 {
			// Nobody is serving it and nobody completed it: give the id
			// back so a retry can start clean. The partial stays (M5-7);
			// the descriptor does not.
			l.mu.Lock()
			delete(l.transfers, id)
			delete(l.names, t.header.Name)
			l.mu.Unlock()
			t.mu.Lock()
			close(t.abandonCh)
			_ = t.f.Close()
			t.mu.Unlock()
		}
	}
}

// receiveFileAgg serves ONE connection of an aggregated transfer. The
// first session of a transfer creates the ledger entry; the rest attach.
// Each session reads chunk headers, writes the bytes at their offset, and
// the session whose chunk completes the bitmap verifies and publishes.
func receiveFileAgg(peerID identity.DeviceID, br *bufio.Reader, st Session, cfg ListenerConfig) error {
	if cfg.Agg == nil {
		fmt.Fprintln(st, "err: aggregation is not wired on this listener")
		return errors.New("mesh: agg session without a ledger")
	}
	if cfg.InboxDir == "" {
		fmt.Fprintln(st, "err: receiver has no inbox configured")
		return errors.New("mesh: no inbox configured")
	}
	_ = st.SetReadDeadline(time.Now().Add(fileAckTimeout))
	line, err := readLine(br, MaxHelloBytes)
	if err != nil {
		return err
	}
	_ = st.SetReadDeadline(time.Time{})
	var h aggHeader
	if err := json.Unmarshal(line, &h); err != nil {
		fmt.Fprintln(st, "err: bad agg header")
		return errors.New("mesh: bad agg header")
	}
	if err := h.validate(); err != nil {
		fmt.Fprintf(st, "err: %v\n", err)
		return err
	}
	// The receiver's OWN cap (ListenerConfig.MaxFileBytes, 0 = the
	// default) — the same rule receiveFile applies. A cap the operator
	// lowered must bind the stripe too.
	cap := cfg.MaxFileBytes
	if cap <= 0 {
		cap = MaxFileBytes
	}
	if h.Size > cap {
		fmt.Fprintf(st, "err: file exceeds receiver cap (%d > %d)\n", h.Size, cap)
		return fmt.Errorf("mesh: file %d bytes exceeds cap %d", h.Size, cap)
	}
	tr, err := cfg.Agg.join(h, cfg.InboxDir, peerID, cfg.OnFile)
	if err != nil {
		fmt.Fprintf(st, "err: %v\n", err)
		return err
	}
	slot := tr.newSessionSlot()
	if _, err := fmt.Fprintln(st, "ok"); err != nil {
		return err
	}
	atomic.AddInt64(&tr.active, 1)
	defer func() {
		atomic.AddInt64(&tr.active, -1)
		cfg.Agg.leave(h.TransferID)
	}()

	buf := make([]byte, h.ChunkSize)
	for {
		_ = st.SetReadDeadline(time.Now().Add(fileChunkWriteTimeout))
		line, err := readLine(br, MaxHelloBytes)
		if err != nil {
			return err
		}
		_ = st.SetReadDeadline(time.Time{})
		if isAggEnd(line) {
			break
		}
		var ch aggChunkHeader
		if err := json.Unmarshal(line, &ch); err != nil {
			fmt.Fprintln(st, "err: bad agg chunk header")
			return errors.New("mesh: bad agg chunk header")
		}
		if ch.Index < 0 || ch.Index >= int64(len(tr.seen)) {
			fmt.Fprintf(st, "err: chunk index %d outside the transfer\n", ch.Index)
			return fmt.Errorf("mesh: agg chunk index %d outside the transfer", ch.Index)
		}
		want := h.ChunkSize
		if ch.Index == int64(len(tr.seen))-1 {
			want = h.Size - ch.Index*h.ChunkSize
		}
		if ch.Len <= 0 || ch.Len > want {
			fmt.Fprintf(st, "err: chunk %d carries %d bytes, want %d\n", ch.Index, ch.Len, want)
			return fmt.Errorf("mesh: agg chunk %d carries %d bytes, want %d", ch.Index, ch.Len, want)
		}
		// The last-chunk rule is exact: a SHORT body is a truncated
		// transfer, and accepting it would shift every later offset.
		if _, err := io.ReadFull(br, buf[:ch.Len]); err != nil {
			return err
		}
		if _, err := tr.f.WriteAt(buf[:ch.Len], ch.Index*h.ChunkSize); err != nil {
			return err
		}
		if err := tr.record(ch.Index, slot); err != nil {
			fmt.Fprintf(st, "err: %v\n", err)
			return err
		}
	}
	// This worker claimed everything it will. The transfer finishes when
	// the BITMAP is full — possibly through the other connection — and
	// this session owes its peer the verdict either way.
	verdict := tr.waitVerdict()
	if verdict == "" {
		return errors.New("mesh: agg transfer abandoned before completion")
	}
	fmt.Fprintln(st, verdict)
	return tr.finalErr
}

// isAggEnd reports whether a line is the worker's end marker.
func isAggEnd(line []byte) bool {
	var e aggEndHeader
	if err := json.Unmarshal(line, &e); err != nil {
		return false
	}
	return e.End
}

// SendFileAgg transfers one file over `connections` DIRECT connections,
// striping chunks across them (M5-26 期 1: two connections, explicit).
//
// FALLBACK IS THE CONTRACT: the first connection's dial failure — an old
// peer refusing the unknown kind, or the direct path simply being down —
// hands the whole transfer to the single-stream SendFile unchanged. A
// refusal must not turn into a failed send when the peer can still serve
// the file the ordinary way.
func SendFileAgg(ctx context.Context, cfg DialConfig, path string, connections int) (FileHeader, error) {
	if connections < 2 {
		return FileHeader{}, fmt.Errorf("mesh: aggregation needs at least 2 connections (got %d)", connections)
	}
	if connections > 8 {
		return FileHeader{}, fmt.Errorf("mesh: aggregation is capped at 8 connections (got %d)", connections)
	}
	f, err := os.Open(path)
	if err != nil {
		return FileHeader{}, fmt.Errorf("mesh: open %s: %w", path, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return FileHeader{}, err
	}
	if !st.Mode().IsRegular() {
		return FileHeader{}, fmt.Errorf("mesh: %s is not a regular file", path)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return FileHeader{}, err
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return FileHeader{}, err
	}
	h := aggHeader{
		TransferID: hex.EncodeToString(id),
		Name:       filepath.Base(path),
		Size:       st.Size(),
		SHA256:     fmt.Sprintf("%x", hash.Sum(nil)),
		ChunkSize:  fileChunkSize,
		Force:      cfg.ForceOverwrite,
	}
	fileHeader := FileHeader{Name: h.Name, Size: h.Size, SHA256: h.SHA256, Force: cfg.ForceOverwrite}
	fallback := func() (FileHeader, error) {
		result, err := SendFile(ctx, cfg, path)
		if err == nil {
			result.Transfer.Requested = connections
			result.Transfer.Fallback = true
		}
		return result, err
	}
	if h.Size == 0 {
		return fallback()
	}

	aggCfg := cfg
	aggCfg.Kind = KindFileAgg
	// DIRECT ONLY (期 1): the picker would happily hand the session to a
	// trunk, and a striped transfer across a trunk gains nothing — every
	// relayed session rides the trunk's ONE join connection. The fallback
	// below hands a relay-reachable peer to the picker'd SendFile.
	link1, err := DialDirect(ctx, aggCfg)
	if err != nil {
		return fallback()
	}
	defer link1.Close()
	if err := announceAgg(link1.Session(), link1.br, h); err != nil {
		return FileHeader{}, fmt.Errorf("mesh: agg announce: %w", err)
	}

	links := []*Link{link1}
	link2, err := DialDirect(ctx, aggCfg)
	if err == nil {
		if aerr := announceAgg(link2.Session(), link2.br, h); aerr != nil {
			_ = link2.Close()
		} else {
			links = append(links, link2)
			defer link2.Close()
		}
	}
	// A refused second connection is NOT a failure: the agg degrades to
	// one worker and the transfer still completes (design §4).

	// Each worker owns one counter. Read them only after wg.Wait: a
	// connection can finish the handshake without carrying any chunks.
	chunksSent := make([]int64, len(links))
	var cursor int64
	start := make(chan struct{})
	errCh := make(chan error, len(links))
	var wg sync.WaitGroup
	for i, link := range links {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each worker reads the source through its OWN handle: a
			// shared handle's seek position would race between workers.
			wf, ferr := os.Open(path)
			if ferr != nil {
				errCh <- fmt.Errorf("mesh: open %s: %w", path, ferr)
				return
			}
			defer wf.Close()
			<-start
			if err := aggWorker(ctx, link.Session(), wf, h, &cursor, &chunksSent[i]); err != nil {
				errCh <- err
			}
		}()
	}
	close(start)
	waitDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(waitDone)
	}()

	// A worker that broke the transfer matters more than a verdict that
	// will never come: abort the receiver sessions so the ledger's active
	// count drops and the transfer is abandoned, then surface the error.
	select {
	case workerErr := <-errCh:
		abortSession(link1.Session())
		if link2 != nil {
			abortSession(link2.Session())
		}
		<-waitDone
		select {
		case e := <-errCh:
			if workerErr == nil {
				workerErr = e
			}
		default:
		}
		return fileHeader, workerErr
	case <-waitDone:
		select {
		case workerErr := <-errCh:
			return fileHeader, workerErr
		default:
		}
	}
	if link2 != nil {
		// Its receiver session waits for the verdict to answer it too;
		// closing the send side tells it this worker is done.
		_ = link2.Session().Close()
	}
	_ = link1.Session().SetReadDeadline(time.Now().Add(fileVerdictTimeout))
	verdict, err := readLine(link1.br, MaxHelloBytes)
	if err != nil {
		return fileHeader, fmt.Errorf("mesh: read agg verdict: %w", err)
	}
	if !bytes.HasPrefix(verdict, []byte("done ")) {
		return fileHeader, fmt.Errorf("mesh: receiver rejected the file: %s", verdict)
	}
	if string(bytes.TrimSpace(verdict)) != "done "+h.SHA256 {
		return fileHeader, fmt.Errorf("mesh: receiver verified a different digest: %s", verdict)
	}
	fileHeader.Transfer = FileTransferStats{
		Path: PathDirect, Requested: connections, Established: len(links),
		Fallback: len(links) < connections,
	}
	for _, n := range chunksSent {
		if n > 0 {
			fileHeader.Transfer.Used++
		}
	}
	return fileHeader, nil
}

// announceAgg sends the transfer header and waits for the receiver's ok.
// The ack is read from `br` — the link's buffered reader, already
// positioned after the hello. A fresh bufio here would swallow bytes the
// buffered reader is owed.
func announceAgg(st Session, br *bufio.Reader, h aggHeader) error {
	line, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(st, "%s\n", line); err != nil {
		return err
	}
	_ = st.SetReadDeadline(time.Now().Add(fileAckTimeout))
	ack, err := readLine(br, MaxHelloBytes)
	if err != nil {
		return err
	}
	_ = st.SetReadDeadline(time.Time{})
	if !bytes.HasPrefix(ack, []byte("ok")) {
		return fmt.Errorf("receiver refused: %s", ack)
	}
	return nil
}

// aggWorker claims chunks from the shared cursor and streams them on its
// own connection. Reads come from the worker's OWN file handle — a shared
// handle's seek position would race.
func aggWorker(ctx context.Context, st Session, f *os.File, h aggHeader, cursor, sent *int64) error {
	chunks := h.chunksOf()
	buf := make([]byte, h.ChunkSize)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		index := atomic.AddInt64(cursor, 1) - 1
		if index >= chunks {
			// Nothing left to claim. Tell the receiver this worker is
			// done — the Session contract has no half-close, so the end
			// is a line.
			end, _ := json.Marshal(aggEndHeader{End: true})
			_ = st.SetWriteDeadline(time.Now().Add(fileChunkWriteTimeout))
			if _, err := fmt.Fprintf(st, "%s\n", end); err != nil {
				return err
			}
			return nil
		}
		off := index * h.ChunkSize
		n := h.ChunkSize
		if off+n > h.Size {
			n = h.Size - off
		}
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.ReadFull(f, buf[:n]); err != nil {
			return err
		}
		head, err := json.Marshal(aggChunkHeader{Index: index, Len: n})
		if err != nil {
			return err
		}
		_ = st.SetWriteDeadline(time.Now().Add(fileChunkWriteTimeout))
		if _, err := fmt.Fprintf(st, "%s\n", head); err != nil {
			return err
		}
		if err := sendFileBody(ctx, st, bytes.NewReader(buf[:n]), n); err != nil {
			return err
		}
		(*sent)++
	}
}
