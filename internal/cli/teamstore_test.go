package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheUnreadableTeamStoreNamesTheExactFix pins the loader's error for
// an unreadable teams.json: the refusal stands (starting with an
// unreadable store would quietly drop every team), but the error must
// carry the exact chown/chmod fix — the real-machine incident
// (teams.json written root:root 0600 against a User=cmesh anchor)
// crash-looped the anchor because the old error gave no hint.
//
// ★ THE MUTATION THAT MAKES THIS RED. In internal/cli/team.go, remove the
// os.IsPermission branch from loadTeamStore — the error loses the hint
// and this guard goes red ("does not name the fix").
func TestTheUnreadableTeamStoreNamesTheExactFix(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads through chmod 000; the permission-error path needs a non-root owner")
	}
	path := filepath.Join(t.TempDir(), "teams.json")
	if err := os.WriteFile(path, []byte(`{"teams":[],"assignments":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	_, err := loadTeamStore(path)
	if err == nil {
		t.Fatal("an unreadable team store loaded without error")
	}
	for _, want := range []string{"chown", "0640"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the unreadable-store error does not name the fix (%q): %v", want, err)
		}
	}
}

// TestTheTeamStoreSaveAlignsWithTheRoster pins the save-side fix: after a
// save, the team store's permission bits match the roster file sitting
// next to it — a root-written 0600 store against a group-readable roster
// is what locked the anchor out. (The uid/gid chown half needs root and
// is exercised on the real anchor; this guard pins the mode alignment,
// which is the part every platform can verify.)
func TestTheTeamStoreSaveAlignsWithTheRoster(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	roster := filepath.Join(dir, "members.json")
	if err := os.WriteFile(roster, []byte("[]"), 0o640); err != nil {
		t.Fatal(err)
	}
	st := &TeamStore{}
	path := filepath.Join(dir, "teams.json")
	if err := st.save(path); err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode().Perm() != 0o640 {
		t.Fatalf("teams.json mode after save = %o, want the roster's 640 (the alignment step must copy the roster's bits)", got.Mode().Perm())
	}
}
