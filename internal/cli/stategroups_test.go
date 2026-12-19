// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// Guards for the one-machine-several-networks state layout (M5-16 stage
// one, docs/design/MULTI-HOMING.md §4): the directory mapping, the name
// grammar (a name becomes a PATH COMPONENT — traversal is refused here),
// the saved-network enumeration, and the --network value parsing.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveNetworkDirKeepsOldLayoutForDefault(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{"", "default"} {
		dir, err := resolveNetworkDir(root, name)
		if err != nil {
			t.Fatalf("resolveNetworkDir(%q): %v", name, err)
		}
		if dir != root {
			t.Fatalf("resolveNetworkDir(%q) = %s, want the root itself %s (the old layout must not move)", name, dir, root)
		}
	}
}

func TestResolveNetworkDirPutsNamedNetworksUnderGroups(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir, err := resolveNetworkDir(root, "team-a")
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(root, "groups", "team-a") {
		t.Fatalf("resolveNetworkDir(team-a) = %s, want %s", dir, filepath.Join(root, "groups", "team-a"))
	}
}

func TestNetworkNameRefusesPathTraversalAndJunk(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"..", ".", "a/b", "a\\b", "A", "has space", "a=cred", "-lead", "under_score", "", strings.Repeat("a", 33)} {
		if err := validNetworkName(name); err == nil {
			t.Errorf("validNetworkName(%q) accepted an invalid name", name)
		}
		// The EMPTY name is the default network (the root itself) in
		// resolveNetworkDir — the grammar above is what guards the flag
		// values, where an empty name cannot occur. Everything else here
		// must be refused before it becomes a path component.
		if name == "" {
			continue
		}
		if _, err := resolveNetworkDir("/tmp/x", name); err == nil {
			t.Errorf("resolveNetworkDir accepted the invalid name %q", name)
		}
	}
	for _, name := range []string{"a", "team-a", "net2", strings.Repeat("a", 32)} {
		if err := validNetworkName(name); err != nil {
			t.Errorf("validNetworkName(%q) refused a valid name: %v", name, err)
		}
	}
}

func TestEnumerateStateNetworks(t *testing.T) {
	t.Parallel()
	t.Run("old layout only", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "discovery.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		nets, err := enumerateStateNetworks(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(nets) != 1 || nets[0].Name != defaultNetworkName || nets[0].Dir != root {
			t.Fatalf("old layout enumerated as %v, want [default → root]", nets)
		}
	})
	t.Run("old layout plus named networks, default first", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "device.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"b", "a"} {
			dir := filepath.Join(root, "groups", name)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "discovery.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		// A groups/ entry that never joined (no discovery.json) is debris,
		// not a network; a FILE named like a directory is not the layout.
		if err := os.MkdirAll(filepath.Join(root, "groups", "pending"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "groups", "notadir"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		nets, err := enumerateStateNetworks(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(nets) != 3 {
			t.Fatalf("enumerated %d networks (%v), want 3", len(nets), nets)
		}
		if nets[0].Name != defaultNetworkName {
			t.Fatalf("the default network is not first: %v", nets)
		}
		if nets[1].Name != "a" || nets[2].Name != "b" {
			t.Fatalf("named networks are not sorted: %v", nets)
		}
	})
	t.Run("empty root", func(t *testing.T) {
		nets, err := enumerateStateNetworks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if len(nets) != 0 {
			t.Fatalf("an empty root enumerated %v", nets)
		}
	})
}

func TestParseJoinNetworkValue(t *testing.T) {
	t.Parallel()
	t.Run("bare name re-enters", func(t *testing.T) {
		spec, err := parseJoinNetworkValue("team-a")
		if err != nil {
			t.Fatal(err)
		}
		if spec.Name != "team-a" || spec.hasEntry() {
			t.Fatalf("bare spec = %+v, want a re-entry spec without an entry", spec)
		}
	})
	t.Run("inline credential", func(t *testing.T) {
		spec, err := parseJoinNetworkValue("team-a=cmesh1.aaa.bbb")
		if err != nil {
			t.Fatal(err)
		}
		if spec.Cred != "cmesh1.aaa.bbb" || !spec.hasEntry() {
			t.Fatalf("inline spec = %+v", spec)
		}
	})
	t.Run("credential file", func(t *testing.T) {
		spec, err := parseJoinNetworkValue("team-a=@/etc/cmesh/a.cred")
		if err != nil {
			t.Fatal(err)
		}
		if spec.CredFile != "/etc/cmesh/a.cred" || spec.Cred != "" || !spec.hasEntry() {
			t.Fatalf("file spec = %+v", spec)
		}
	})
	t.Run("junk after = is refused, not guessed", func(t *testing.T) {
		if _, err := parseJoinNetworkValue("team-a=notacredential"); err == nil {
			t.Fatal("a value that is neither a credential nor an @file was accepted")
		}
		if _, err := parseJoinNetworkValue("team-a=@"); err == nil {
			t.Fatal("an empty @file path was accepted")
		}
		if _, err := parseJoinNetworkValue("../evil"); err == nil {
			t.Fatal("a traversal name was accepted")
		}
		if _, err := parseJoinNetworkValue("=cmesh1.aaa.bbb"); err == nil {
			t.Fatal("an empty network name was accepted")
		}
	})
}

func TestHasNetworkLayoutNeedsADirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if hasNetworkLayout(root) {
		t.Fatal("a fresh root reports the multi-network layout")
	}
	if err := os.WriteFile(filepath.Join(root, "groups"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hasNetworkLayout(root) {
		t.Fatal("a FILE named groups/ is not the multi-network layout")
	}
	if err := os.Remove(filepath.Join(root, "groups")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "groups"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !hasNetworkLayout(root) {
		t.Fatal("a groups/ DIRECTORY is the multi-network layout")
	}
}

func TestStateNetworkDirCombinesStateAndNetwork(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir, err := stateNetworkDir(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if dir != root {
		t.Fatalf("no network: dir = %s, want %s", dir, root)
	}
	dir, err = stateNetworkDir(root, "team-a")
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(root, "groups", "team-a") {
		t.Fatalf("named network: dir = %s, want %s", dir, filepath.Join(root, "groups", "team-a"))
	}
	// An explicit state that is EMPTY must fall to the home default, not to
	// a relative "groups/<name>" — the same rule stateDir alone follows.
	if _, err := stateNetworkDir("", "team-a"); err != nil {
		t.Fatalf("the default home root with a network: %v", err)
	}
}
