// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/identity"
)

// A fully received part can still be waiting for publication after a crash.
func TestResumeCompletePartWithoutBody(t *testing.T) {
	inbox := t.TempDir()
	body := []byte("abcd")
	if err := os.WriteFile(filepath.Join(inbox, "old.bin.part"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	reply, err := deliverFrom(t, inbox, "old.bin", body, nil)
	want := fmt.Sprintf("ok 4\ndone %x\n", sha256.Sum256(body))
	if err != nil || reply != want {
		t.Fatalf("legacy transfer: reply %q, error %v, want %q", reply, err, want)
	}
}

func TestResumeOffsetOnlyRestartsForProvenMismatch(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "source")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("abcd"); err != nil {
		t.Fatal(err)
	}
	h := FileHeader{Size: 4, PrefixProof: true}
	proof := fmt.Sprintf("ok 3 %x", sha256.Sum256([]byte("abc")))
	for ack, want := range map[string]int64{"ok": 0, "ok 0": 0, "ok 3": 3, proof: 3} {
		if off, err := fileResumeOffset(f, h, ack); err != nil || off != want {
			t.Fatalf("%q: offset %d, error %v, want %d", ack, off, err, want)
		}
	}
	wrong := fmt.Sprintf("ok 3 %x", sha256.Sum256([]byte("xyz")))
	if _, err := fileResumeOffset(f, h, wrong); !errors.Is(err, errFilePrefixChanged) {
		t.Fatalf("different prefix: %v", err)
	}
	for _, ack := range []string{"", "okay", "ok x", "ok -1", "ok 5", "ok 3 bad", "ok 3 " + strings.Repeat("g", 64), proof + " extra"} {
		if _, err := fileResumeOffset(f, h, ack); err == nil || errors.Is(err, errFilePrefixChanged) {
			t.Fatalf("invalid ack %q must fail without restarting: %v", ack, err)
		}
	}
	if err := f.Truncate(1); err != nil {
		t.Fatal(err)
	}
	if _, err := fileResumeOffset(f, h, proof); !errors.Is(err, io.EOF) {
		t.Fatalf("expected a local read error after truncation, got %v", err)
	}
	h.Restart = true
	if _, err := fileResumeOffset(f, h, "ok 3"); err == nil || errors.Is(err, errFilePrefixChanged) {
		t.Fatalf("restart accepted a nonzero offset or triggered another restart: %v", err)
	}
}

// Close a live QUIC link after the receiver has persisted an unaligned
// prefix. The second link must deliver the remainder at exactly that offset.
func TestResumeAfterDirectLinkCloses(t *testing.T) {
	f := newDirectFixture(t)
	inbox := t.TempDir()
	l, err := NewListener(context.Background(), ListenerConfig{
		Device: f.aline, Members: MemberListAdapter{List: f.members},
		Addrs: []string{"127.0.0.1:0"}, InboxDir: inbox,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	body := bytes.Repeat([]byte("resume"), 32768)
	const offset = 65539
	name := "interrupted.bin"
	src := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(src, body, 0o600); err != nil {
		t.Fatal(err)
	}
	link := dialTo(t, f, l.BoundAddrs(), KindFile)
	st := link.Session()
	if err := st.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(st, `{"name":%q,"size":%d,"sha256":"%x","prefix_proof":true}`+"\n", name, len(body), sha256.Sum256(body)); err != nil {
		t.Fatal(err)
	}
	if ack, err := readLine(link.Reader(), MaxHelloBytes); err != nil || string(ack) != "ok" {
		t.Fatalf("initial ack %q, error %v", ack, err)
	}
	if n, err := st.Write(body[:offset]); err != nil || n != offset {
		t.Fatalf("sent %d prefix bytes, error %v", n, err)
	}
	final := filepath.Join(inbox, name)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if info, err := os.Stat(final + ".part"); err == nil && info.Size() == offset {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("receiver did not persist the complete prefix")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := link.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(final); !os.IsNotExist(err) {
		t.Fatalf("premature publication: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h, err := SendFile(ctx, DialConfig{
		Device: f.bob, Resolver: MemberListAdapter{List: f.members},
		Target: f.aline.ID(), Endpoints: l.BoundAddrs(),
	}, src)
	if err != nil || h.Restart || h.ResumeFrom != offset {
		t.Fatalf("resumed from %d, restart=%t, error %v", h.ResumeFrom, h.Restart, err)
	}
	if got, err := os.ReadFile(final); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("wrong contents after reconnect: got %d bytes, error %v", len(got), err)
	}
	if _, err := os.Stat(final + ".part"); !os.IsNotExist(err) {
		t.Fatalf("part after delivery: %v", err)
	}
}

func TestResumeRestartKeepsExistingDestination(t *testing.T) {
	inbox := t.TempDir()
	path := filepath.Join(inbox, "same.bin")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".part", []byte("long stale prefix"), 0o600); err != nil {
		t.Fatal(err)
	}
	reply, err := deliverRestartFull(t, inbox, "same.bin", []byte("new"))
	if err == nil || !strings.Contains(reply, "already has a file") {
		t.Fatalf("restart changed the overwrite policy: %q, %v", reply, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
		t.Fatalf("destination changed: %q, %v", got, err)
	}
}

func TestResumeRefusesUnusablePartBeforeAck(t *testing.T) {
	inbox := t.TempDir()
	part := filepath.Join(inbox, "busy.bin.part")
	if err := os.Mkdir(part, 0o700); err != nil {
		t.Fatal(err)
	}
	reply, err := deliverRestartFull(t, inbox, "busy.bin", []byte("new"))
	if err == nil || !strings.HasPrefix(reply, "err:") {
		t.Fatalf("acknowledged an unusable partial file: %q, %v", reply, err)
	}
	if info, err := os.Stat(part); err != nil || !info.IsDir() {
		t.Fatal("existing directory changed")
	}
}

func TestTheResumedAckCarriesThePrefixHash(t *testing.T) {
	inbox := t.TempDir()
	body := []byte("0123456789")

	if _, err := deliverPartial(t, inbox, "ack.bin", body, 4); err == nil {
		t.Fatal("the truncated delivery succeeded")
	}

	var stream bytes.Buffer
	fmt.Fprintf(&stream, `{"name":"ack.bin","size":%d,"sha256":"%x","prefix_proof":true}`+"\n", len(body), sha256.Sum256(body))
	stream.Write(body[4:])
	st := &fileTestSession{}
	err := receiveFile("sender", bufio.NewReader(&stream), st, ListenerConfig{InboxDir: inbox})
	reply := st.String()
	if err != nil {
		t.Fatalf("the resumed delivery failed: %v (reply %q)", err, reply)
	}
	first := strings.TrimSpace(strings.SplitN(reply, "\n", 2)[0])
	want := fmt.Sprintf("ok 4 %x", sha256.Sum256(body[:4]))
	if first != want {
		t.Fatalf("the resumed ack is %q, want %q — without the prefix hash "+
			"the sender cannot tell a stale prefix from a live one before it resends",
			first, want)
	}

	// A fresh transfer still answers exactly "ok".
	freshReply, err := deliverFull(t, t.TempDir(), "fresh.bin", []byte("x"))
	if err != nil {
		t.Fatalf("the fresh delivery failed: %v (reply %q)", err, freshReply)
	}
	freshFirst := strings.TrimSpace(strings.SplitN(freshReply, "\n", 2)[0])
	if freshFirst != "ok" {
		t.Fatalf("the fresh ack is %q, want exactly %q", freshFirst, "ok")
	}
}

// TestAResumedTransferRestartsWhenTheSourcePrefixChanged: the receiver
// holds half of the OLD file, the source has been replaced by a file
// with a different prefix and the same name. The transfer must still
// succeed — one restarted session sends the whole file — and what
// lands in the inbox is the file the sender holds now.
func TestAResumedTransferRestartsWhenTheSourcePrefixChanged(t *testing.T) {
	f := newDirectFixture(t)
	inbox := t.TempDir()
	savedCh := make(chan string, 1)
	l, err := NewListener(context.Background(), ListenerConfig{
		Device:   f.aline,
		Members:  MemberListAdapter{List: f.members},
		Addrs:    []string{"127.0.0.1:0"},
		InboxDir: inbox,
		OnFile: func(from identity.DeviceID, savedPath string, h FileHeader) {
			savedCh <- savedPath
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)

	stale := bytes.Repeat([]byte{0xAA}, 4096)
	fresh := bytes.Repeat([]byte{0xBB}, 4096)

	// Plant the receiver's bookkeeping the way an interrupted transfer
	// leaves it: half of the OLD file.
	if _, err := deliverPartial(t, inbox, "changed.bin", stale, 2048); err == nil {
		t.Fatal("the truncated delivery succeeded")
	}

	src := filepath.Join(t.TempDir(), "changed.bin")
	if err := os.WriteFile(src, fresh, 0o600); err != nil {
		t.Fatal(err)
	}

	h, err := SendFile(context.Background(), DialConfig{
		Device:           f.bob,
		Resolver:         MemberListAdapter{List: f.members},
		Target:           f.aline.ID(),
		Endpoints:        l.BoundAddrs(),
		HandshakeTimeout: 5 * time.Second,
	}, src)
	if err != nil {
		t.Fatalf("SendFile with a changed source prefix failed: %v", err)
	}
	if h.SHA256 != fmt.Sprintf("%x", sha256.Sum256(fresh)) {
		t.Fatal("sender-side sha mismatch")
	}
	select {
	case saved := <-savedCh:
		got, err := os.ReadFile(saved)
		if err != nil {
			t.Fatalf("saved file unreadable: %v", err)
		}
		if !bytes.Equal(got, fresh) {
			t.Fatalf("the delivered file is not the source the sender holds now")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OnFile never fired")
	}
}

// TestAResumedTransferStillResumesWhenTheSourceAppended: a source that
// only GREW since the interrupted attempt keeps a valid prefix — the
// retry must still resume from what the receiver holds, not restart.
// This pins the check to the prefix hash: comparing the whole-file
// hash here would turn every append into a full resend.
func TestAResumedTransferStillResumesWhenTheSourceAppended(t *testing.T) {
	f := newDirectFixture(t)
	inbox := t.TempDir()
	savedCh := make(chan string, 1)
	l, err := NewListener(context.Background(), ListenerConfig{
		Device:   f.aline,
		Members:  MemberListAdapter{List: f.members},
		Addrs:    []string{"127.0.0.1:0"},
		InboxDir: inbox,
		OnFile: func(from identity.DeviceID, savedPath string, h FileHeader) {
			savedCh <- savedPath
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)

	grown := append(bytes.Repeat([]byte{0xAA}, 40), bytes.Repeat([]byte{0xBB}, 60)...)

	// Interrupt the OLD (short) file after 15 bytes; the prefix of the
	// grown source is the same bytes.
	if _, err := deliverPartial(t, inbox, "grown.bin", grown[:40], 15); err == nil {
		t.Fatal("the truncated delivery succeeded")
	}

	src := filepath.Join(t.TempDir(), "grown.bin")
	if err := os.WriteFile(src, grown, 0o600); err != nil {
		t.Fatal(err)
	}

	h, err := SendFile(context.Background(), DialConfig{
		Device:           f.bob,
		Resolver:         MemberListAdapter{List: f.members},
		Target:           f.aline.ID(),
		Endpoints:        l.BoundAddrs(),
		HandshakeTimeout: 5 * time.Second,
	}, src)
	if err != nil {
		t.Fatalf("SendFile with a grown source failed: %v", err)
	}
	if h.ResumeFrom != 15 {
		t.Fatalf("ResumeFrom is %d, want 15 — a source whose prefix is intact "+
			"must resume from what the receiver already holds, not restart", h.ResumeFrom)
	}
	select {
	case saved := <-savedCh:
		got, err := os.ReadFile(saved)
		if err != nil {
			t.Fatalf("saved file unreadable: %v", err)
		}
		if !bytes.Equal(got, grown) {
			t.Fatalf("the delivered file is not the grown source")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OnFile never fired")
	}
}

// deliverRestartFull runs the receive path with a header that carries
// the restart key and the WHOLE body — what the sender's restarted
// session looks like on the wire.
//
// The header is built by hand so the contract stays pinned at the
// wire level: any peer that puts "restart":true in the JSON gets the
// drop-the-part behavior, whatever struct it marshalled from.
func deliverRestartFull(t *testing.T, inbox, name string, body []byte) (string, error) {
	t.Helper()
	sum := sha256.Sum256(body)
	hdr := fmt.Sprintf(`{"name":%q,"size":%d,"sha256":%q,"restart":true}`,
		name, len(body), fmt.Sprintf("%x", sum[:]))
	var stream bytes.Buffer
	stream.WriteString(hdr)
	stream.WriteByte('\n')
	stream.Write(body)

	st := &fileTestSession{}
	err := receiveFile("sender", bufio.NewReader(&stream), st, ListenerConfig{InboxDir: inbox})
	return st.String(), err
}

// TestTheRestartHeaderDropsThePartBeforeItIsTrusted: a header with the
// restart key must throw the stale .part away BEFORE the trust rule
// runs — the sender has already established that the prefix does not
// belong to this file. The ack goes back bare "ok" and the whole body
// lands as a fresh transfer.
func TestTheRestartHeaderDropsThePartBeforeItIsTrusted(t *testing.T) {
	inbox := t.TempDir()
	body := []byte("0123456789")

	if _, err := deliverPartial(t, inbox, "restart.bin", body, 4); err == nil {
		t.Fatal("the truncated delivery succeeded")
	}

	reply, err := deliverRestartFull(t, inbox, "restart.bin", body)
	if err != nil {
		t.Fatalf("the restarted delivery failed: %v (reply %q)", err, reply)
	}
	first := strings.TrimSpace(strings.SplitN(reply, "\n", 2)[0])
	if first != "ok" {
		t.Fatalf("the restarted ack is %q, want exactly %q — the restart flag "+
			"must drop the stale prefix, not resume from it", first, "ok")
	}
	got, err := os.ReadFile(filepath.Join(inbox, "restart.bin"))
	if err != nil {
		t.Fatalf("the file was not delivered: %v", err)
	}
	if string(got) != string(body) {
		t.Fatalf("the delivered file is %q, want %q", got, body)
	}
	if _, err := os.Stat(filepath.Join(inbox, "restart.bin.part")); err == nil {
		t.Fatalf("the partial file survived a completed transfer")
	}
}
