package mesh

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Reproduction for the finding in alpha id=655: the run verb @cat branch
// opened a directory, read EISDIR as a plain read error and silently broke
// out of the copy loop, reporting rc=0 with empty output. Per the id=648
// section-3 ruling a @cat on a non-regular file must be a failure with a
// reason, mirroring the get verb's IsRegular check (get.go).
func TestRunCatDirectoryFails(t *testing.T) {
	f := newDirectFixture(t)
	l, share := startShareListener(t, f)
	if err := os.Mkdir(filepath.Join(share, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	link, err := DialDirect(context.Background(), DialConfig{
		Device:           f.bob,
		Resolver:         MemberListAdapter{List: f.members},
		Target:           f.aline.ID(),
		Endpoints:        l.BoundAddrs(),
		Kind:             KindRun,
		HandshakeTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	request, err := json.Marshal(RunRequest{Verb: "@cat", Args: []string{"subdir"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(link.Stream(), "%s\n", request); err != nil {
		t.Fatal(err)
	}
	var sawErr bool
	for {
		tag, payload, err := readRunFrame(link.br)
		if err != nil {
			t.Fatal(err)
		}
		switch tag {
		case RunTagOut:
			t.Fatalf("@cat on a directory emitted stdout: %q", payload)
		case RunTagErr:
			sawErr = true
		case RunTagExit:
			code := binary.BigEndian.Uint32(payload)
			if !sawErr {
				t.Fatalf("@cat on a directory exited rc=%d with no error frame", code)
			}
			if code == 0 {
				t.Fatalf("@cat on a directory exited rc=0, want non-zero with a reason")
			}
			return
		default:
			t.Fatalf("unknown run tag %q", tag)
		}
	}
}
