// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestTheRoomClosedLogRedactsTheRoomLabel: every room label that reaches a
// log line is the short redacted prefix, not the full label. The "paired"
// line already went through redactRoom; the "room closed" line skipped it —
// an external tester's packet capture showed the full 32-hex label in that
// one line, defeating the redaction everywhere else. A room label is derived
// from the shared code, so the full label is an offline-guessable verifier
// for the code: it belongs in no log in full.
//
// The capture buffer sits behind a mutex: the relay's splice goroutine
// writes the closure line while this test's poll loop reads the buffer, and
// a plain bytes.Buffer raced under -race on the first version.
type logCapture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *logCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func (c *logCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func TestTheRoomClosedLogRedactsTheRoomLabel(t *testing.T) {
	var logs logCapture

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	cfg := DefaultConfig()
	cfg.Addr = addr
	cfg.PairTimeout = 5 * time.Second
	cfg.Logger = slog.New(slog.NewTextHandler(&logs, nil))

	srv := New(cfg)
	hs := srv.HTTPServer()
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = hs.Shutdown(ctx)
		<-errc
	}
	defer stop()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The label shape secure.RoomID produces: 32 lowercase hex chars.
	const room = "0123456789abcdef0123456789abcdef"
	a := dial(t, fmt.Sprintf("ws://%s/ws", addr), room, "A")
	b := dial(t, fmt.Sprintf("ws://%s/ws", addr), room, "B")

	if err := a.Send([]byte("redaction probe")); err != nil {
		t.Fatal(err)
	}
	_ = b.SetReadDeadline(time.Now().Add(deliveryDeadline))
	if _, err := b.Recv(); err != nil {
		t.Fatalf("recv: %v", err)
	}

	// Either side closing ends the splice, and the splice logs the closure.
	a.Close()
	b.Close()

	closed := false
	for i := 0; i < 100; i++ {
		if strings.Contains(logs.String(), "room closed") {
			closed = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !closed {
		t.Fatalf("the relay never logged the room closure:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), room) {
		t.Fatalf("the room closure log carries the FULL room label (only the %d-char prefix may appear):\n%s", len(redactRoom(room)), logs.String())
	}
	if !strings.Contains(logs.String(), redactRoom(room)) {
		t.Fatalf("the room closure log names no redacted label at all:\n%s", logs.String())
	}
}
