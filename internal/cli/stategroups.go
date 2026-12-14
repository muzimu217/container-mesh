// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// One machine, several networks (M5-16 stage one: pure OUTBOUND multi-
// homing, no listener changes).
//
// The state directory today is "one directory, one network": device.json,
// discovery.json and inbox/ all sit directly under --state. Stage one keeps
// that untouched and adds ONE rule: a network NAMED on the command line gets
// its own subdirectory.
//
//	<root>/                      ← --state; the old layout, network "default"
//	├── device.json
//	├── discovery.json
//	├── inbox/
//	└── groups/                  ← named networks
//	    └── <network>/
//	        ├── device.json       ← that network's own device identity
//	        ├── discovery.json    ← that network's account/anchor/endpoints
//	        └── inbox/
//
// The mapping lives in resolveNetworkDir and is used by every command that
// reads per-network state (join, status, init, and the one-shot dialers).
// No --network flag means the old layout, byte for byte — existing callers
// keep working without a migration.
//
// The design this implements is docs/design/MULTI-HOMING.md §4 (state
// layout) with the stage-one scoping from docs/design/M5-EXECUTION.md §4.5:
// identity per directory, connection per parameters, and NO shared-listener
// work yet (SNI inbound certificate selection is stage two).

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// networkLayoutDir is the subdirectory of the state root that holds the
// named networks. The name is a layout sentinel: a state root that contains
// this directory (as a directory) is in the multi-network layout.
const networkLayoutDir = "groups"

// defaultNetworkName is the network a command joins when none is named. It
// maps to the state root ITSELF (the old layout), not to a groups/default
// subdirectory — that is what keeps every existing deployment and every
// existing test working without a migration.
const defaultNetworkName = "default"

// networkNamePattern is the whole grammar of a network name: lowercase
// letters, digits and hyphens, 1-32 characters, starting with a letter or
// digit. Anything else is refused BEFORE it becomes a path component — a
// name like "..", "a/b" or "." would otherwise escape the groups directory
// (path traversal through an operator-supplied flag).
var networkNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// validNetworkName rejects names that cannot be a directory under groups/.
func validNetworkName(name string) error {
	if name == "" {
		return fmt.Errorf("a network name is required (lowercase letters, digits, hyphens; 1-32 characters)")
	}
	if !networkNamePattern.MatchString(name) {
		return fmt.Errorf(
			"%q is not a valid network name: use lowercase letters, digits and hyphens, "+
				"1-32 characters, starting with a letter or digit", name)
	}
	return nil
}

// resolveNetworkDir maps (state root, network name) to the directory that
// holds that network's device.json and discovery.json.
//
//	"" / "default" → the root itself (the old single-network layout)
//	any other name → <root>/groups/<name>
//
// Every per-network file location is derived here and nowhere else, so the
// layout has exactly one definition.
func resolveNetworkDir(root, network string) (string, error) {
	if network == "" || network == defaultNetworkName {
		return root, nil
	}
	if err := validNetworkName(network); err != nil {
		return "", err
	}
	return filepath.Join(root, networkLayoutDir, network), nil
}

// stateNetworkDir is resolveNetworkDir over the --state flag value (which
// may be empty: the default state root under the home directory is then
// used).
func stateNetworkDir(explicitState, network string) (string, error) {
	root, err := stateDir(explicitState)
	if err != nil {
		return "", err
	}
	return resolveNetworkDir(root, network)
}

// stateNetwork is one network a state root holds: its name and the
// directory its per-network files live in.
type stateNetwork struct {
	Name string
	Dir  string
}

// hasNetworkLayout reports whether the state root uses the multi-network
// layout (a groups/ DIRECTORY exists). A stray FILE named groups/ does not
// count — the layout is what carries the meaning, not the name.
func hasNetworkLayout(root string) bool {
	info, err := os.Stat(filepath.Join(root, networkLayoutDir))
	return err == nil && info.IsDir()
}

// enumerateStateNetworks lists the networks a state root holds.
//
// The old layout (device.json or discovery.json directly under the root)
// comes first as the network named "default"; then every groups/<name>
// subdirectory that has joined a network (discovery.json), sorted by name
// so reports are stable. Subdirectories without a discovery.json are not
// networks — they are debris from a failed join and hiding them from status
// would hide the debris.
func enumerateStateNetworks(root string) ([]stateNetwork, error) {
	var out []stateNetwork
	_, devErr := os.Stat(filepath.Join(root, "device.json"))
	_, cfgErr := os.Stat(filepath.Join(root, "discovery.json"))
	if devErr == nil || cfgErr == nil {
		out = append(out, stateNetwork{Name: defaultNetworkName, Dir: root})
	}
	entries, err := os.ReadDir(filepath.Join(root, networkLayoutDir))
	if err != nil {
		// No groups/ directory: the old layout only.
		return out, nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, networkLayoutDir, e.Name(), "discovery.json")); err != nil {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, stateNetwork{Name: n, Dir: filepath.Join(root, networkLayoutDir, n)})
	}
	return out, nil
}

// joinNetworkSpec is one network named on a join command line, with the way
// in: an inline credential, a credential file, or nothing (re-enter the
// network from its saved configuration).
type joinNetworkSpec struct {
	Name     string // "" means the default network (the state root itself)
	Cred     string // inline credential ("name=cmesh1.…")
	CredFile string // credential file path ("name=@/path")
	// TrunkEndpoint/TrunkID attach THIS network's relay trunk (stage one's
	// answer to "how do peers reach a pure-outbound member"): the group
	// process dials the trunk and keeps that connection open so the anchor
	// can reach it BACK over it (D73). Empty = no trunk for this network;
	// a network without a trunk is visible and can reach others, but is
	// not reachable for relayed sessions. Set via --network-trunk
	// <name>=<endpoint>,<trunk-device-id>.
	TrunkEndpoint string
	TrunkID       string
}

// parseJoinNetworkValue parses one --network flag value:
//
//	<name>            re-enter this network from its saved configuration
//	<name>=cmesh1.…   join with this credential
//	<name>=@/path     join with the credential in this file
//
// The credential travels INSIDE the network's spec, so one join command
// line can name several networks without positional pairing ("--network a
// --cred X --network b --cred Y" would be ambiguous in the flag package's
// repeat processing). A bare host name stays off the command line through
// the @file form — the same reason --cred-file exists.
func parseJoinNetworkValue(v string) (joinNetworkSpec, error) {
	name := v
	payload := ""
	if i := strings.Index(v, "="); i >= 0 {
		name, payload = v[:i], v[i+1:]
	}
	if err := validNetworkName(name); err != nil {
		return joinNetworkSpec{}, err
	}
	spec := joinNetworkSpec{Name: name}
	if payload == "" {
		return spec, nil
	}
	if strings.HasPrefix(payload, "@") {
		rest := strings.TrimPrefix(payload, "@")
		if rest == "" {
			return joinNetworkSpec{}, fmt.Errorf(
				"--network %s=@: the credential file path after @ is empty", name)
		}
		spec.CredFile = rest
		return spec, nil
	}
	if !looksLikeCredential(payload) {
		return joinNetworkSpec{}, fmt.Errorf(
			"--network %s=: the value after = must be a credential (cmesh1.…) or a file path with an @ prefix (@/path/to/cred)", name)
	}
	spec.Cred = payload
	return spec, nil
}

// specHasEntry says whether the spec carries its own way into the network
// (a credential). A spec without one re-enters from the saved
// configuration.
func (s joinNetworkSpec) hasEntry() bool {
	return s.Cred != "" || s.CredFile != ""
}
