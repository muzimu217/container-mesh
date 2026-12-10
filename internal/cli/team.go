// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// `cmesh team` — the account owner's user-group (用户组) commands, MVP
// phase 1: auditable single-layer grouping.
//
// Design invariants this file must keep:
//
//   - Teams live in the account owner's state directory (teams.json). The
//     TeamID is the stable identifier; the Name is display-only and may be
//     renamed with `team rename` (or by re-adding) without invalidating
//     any assignment.
//   - Membership travels as an account-SIGNED TeamAssignment. Removing a
//     device from a team deletes the assignment record — the roster file
//     the anchor watches is then rewritten WITHOUT the assignment, so the
//     anchor's hot reload drops it and the device falls back to 未归属.
//   - There is no default group: an unassigned device is 未归属 everywhere.
//   - Bounds: discovery.MaxTeamsPerAccount teams, discovery.MaxDevicesPerTeam
//     devices per team, MaxTeamNameLen bytes per name, valid UTF-8, no
//     control characters.

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/muzimu217/container-mesh/internal/discovery"
	"github.com/muzimu217/container-mesh/internal/identity"
)

// teamFileName is the account owner's team registry + assignment store.
const teamFileName = "teams.json"

// TeamStore is the on-disk shape. The assignments carry their account
// signatures: the anchor verifies them on load, so a hand-edited file
// cannot inject a membership — it must be SIGNED to take effect.
type TeamStore struct {
	Teams       []*identity.Team           `json:"teams"`
	Assignments []*identity.TeamAssignment `json:"assignments"`
}

func teamStorePath(dir string) string { return filepath.Join(dir, teamFileName) }

func loadTeamStore(path string) (*TeamStore, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &TeamStore{}, nil
		}
		// An UNREADABLE store is not a tampered one: the real-machine
		// incident (teams.json written root:root 0600, the anchor running
		// as User=cmesh) crash-looped the anchor because this loader
		// refused a permission error with no hint. The refusal stands —
		// starting with an unreadable store would quietly drop every
		// team — but the error now carries the exact fix.
		if os.IsPermission(err) {
			return nil, fmt.Errorf("%s: %w — fix with: chown <service-user> %s && chmod 0640 %s (the anchor runs as User=cmesh)", path, err, path, path)
		}
		return nil, err
	}
	var st TeamStore
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &st, nil
}

func (st *TeamStore) save(path string) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	// Align the file's ownership with the roster sitting next to it. The
	// real-machine incident this closes: the team CLI ran as root and
	// wrote root:root 0600, while the anchor service (User=cmesh) could
	// not read its own team store — the loader refused it as tampering
	// and the anchor crash-looped. The roster file is the deployment's
	// source of truth for "who owns the state": same owner, same group,
	// group-readable. As non-root the chown is a no-op (already the same
	// user); a chown error is ignored because the WRITE already succeeded
	// and the anchor can still be fixed by hand — the loader's error now
	// names that fix exactly.
	alignOwnerToRoster(path, filepath.Join(filepath.Dir(path), "members.json"))
	return nil
}

func (st *TeamStore) findTeam(teamID string) *identity.Team {
	for _, t := range st.Teams {
		if t.TeamID == teamID {
			return t
		}
	}
	return nil
}

func validTeamDisplayName(name string) error {
	if name == "" {
		return errors.New("team name must not be empty")
	}
	if len(name) > discovery.MaxTeamNameLen {
		return fmt.Errorf("team name is %d bytes, max %d", len(name), discovery.MaxTeamNameLen)
	}
	if !utf8.ValidString(name) {
		return errors.New("team name is not valid UTF-8")
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return errors.New("team name must not contain control characters")
	}
	return nil
}

func runTeam(args []string) error {
	if len(args) == 0 {
		return ExitError{Code: 2, Err: errors.New(
			"usage: cmesh team add --name NAME | team rename --team-id ID --name NAME | team list | team remove --team-id ID | " +
				"team assign-device --team-id ID --device DEVICE_ID | team remove-device --team-id ID --device DEVICE_ID")}
	}
	switch args[0] {
	case "add":
		return runTeamAdd(args[1:])
	case "rename":
		return runTeamRename(args[1:])
	case "list":
		return runTeamList(args[1:])
	case "remove":
		return runTeamRemove(args[1:])
	case "assign-device":
		return runTeamAssignDevice(args[1:])
	case "remove-device":
		return runTeamRemoveDevice(args[1:])
	default:
		return ExitError{Code: 2, Err: fmt.Errorf("unknown team subcommand %q", args[0])}
	}
}

// loadAccountForTeam is the owner-side precondition shared by every team
// subcommand: the account key lives in this state directory, and whoever
// runs the command can sign with it. A member device has no account.json
// and therefore no team commands.
func loadAccountForTeam(state, pass string) (string, *identity.Account, *TeamStore, error) {
	dir, err := stateDir(state)
	if err != nil {
		return "", nil, nil, err
	}
	accPath := identity.IdentityPath(dir, identity.AccountFileName)
	if _, err := os.Stat(accPath); err != nil {
		return dir, nil, nil, fmt.Errorf("%s not found; team commands are account-owner commands: run cmesh account create first", accPath)
	}
	phrase, err := readPassphrase(pass, "account passphrase")
	if err != nil {
		return dir, nil, nil, err
	}
	acc, err := identity.LoadAccount(accPath, phrase)
	if err != nil {
		return dir, nil, nil, err
	}
	st, err := loadTeamStore(teamStorePath(dir))
	if err != nil {
		return dir, nil, nil, err
	}
	return dir, acc, st, nil
}

// validateBounds refuses a store that would exceed the MVP bounds.
func validateBounds(st *TeamStore) error {
	if len(st.Teams) > discovery.MaxTeamsPerAccount {
		return fmt.Errorf("this account already has %d teams, max %d", len(st.Teams), discovery.MaxTeamsPerAccount)
	}
	perTeam := map[string]int{}
	for _, a := range st.Assignments {
		perTeam[a.TeamID]++
	}
	for tid, n := range perTeam {
		if n > discovery.MaxDevicesPerTeam {
			return fmt.Errorf("team %s holds %d devices, max %d", tid, n, discovery.MaxDevicesPerTeam)
		}
	}
	return nil
}

func runTeamAdd(args []string) error {
	fs := flag.NewFlagSet("team add", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("account-passphrase", "", "passphrase for the account file (for scripting)")
	name := fs.String("name", "", "team display name (renameable; the TeamID is the stable identifier)")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if err := validTeamDisplayName(*name); err != nil {
		return ExitError{Code: 2, Err: fmt.Errorf("--name: %w", err)}
	}
	dir, acc, st, err := loadAccountForTeam(*state, *pass)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if len(st.Teams) >= discovery.MaxTeamsPerAccount {
		return ExitError{Code: 1, Err: fmt.Errorf("this account already has %d teams, max %d", len(st.Teams), discovery.MaxTeamsPerAccount)}
	}
	_ = acc // loaded to prove the account key is available (owner-only command)
	teamID, err := randomTeamID()
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	t := &identity.Team{TeamID: teamID, Name: *name, CreatedAt: time.Now().UTC()}
	st.Teams = append(st.Teams, t)
	if err := validateBounds(st); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if err := st.save(teamStorePath(dir)); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	fmt.Fprintf(os.Stderr, "team created: %s (name %q)\n", teamID, *name)
	fmt.Fprintf(os.Stderr, "  assign a device: cmesh team assign-device --team-id %s --device DEVICE_ID\n", teamID)
	return nil
}

func randomTeamID() (string, error) {
	// TeamID is a short stable identifier, not a secret: readable beats
	// cryptographic here — uniqueness within the account is what matters.
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	out := make([]byte, len(raw))
	for i, b := range raw {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return "team-" + string(out), nil
}

func runTeamRename(args []string) error {
	fs := flag.NewFlagSet("team rename", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("account-passphrase", "", "passphrase for the account file (for scripting)")
	teamID := fs.String("team-id", "", "the team's stable TeamID")
	name := fs.String("name", "", "new display name")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if *teamID == "" {
		return ExitError{Code: 2, Err: errors.New("--team-id is required")}
	}
	if err := validTeamDisplayName(*name); err != nil {
		return ExitError{Code: 2, Err: fmt.Errorf("--name: %w", err)}
	}
	dir, _, st, err := loadAccountForTeam(*state, *pass)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	t := st.findTeam(*teamID)
	if t == nil {
		return ExitError{Code: 1, Err: fmt.Errorf("no team %s in %s (cmesh team list)", *teamID, dir)}
	}
	t.Name = *name
	if err := st.save(teamStorePath(dir)); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	fmt.Fprintf(os.Stderr, "team %s renamed to %q (TeamID unchanged, assignments still valid)\n", *teamID, *name)
	return nil
}

func runTeamList(args []string) error {
	fs := flag.NewFlagSet("team list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("account-passphrase", "", "passphrase for the account file (for scripting)")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	dir, _, st, err := loadAccountForTeam(*state, *pass)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if len(st.Teams) == 0 {
		fmt.Fprintf(os.Stderr, "no teams in %s (cmesh team add --name NAME)\n", dir)
		return nil
	}
	sort.Slice(st.Teams, func(i, j int) bool { return st.Teams[i].TeamID < st.Teams[j].TeamID })
	fmt.Fprintf(os.Stderr, "teams in %s\n", teamStorePath(dir))
	for _, t := range st.Teams {
		members := []string{}
		for _, a := range st.Assignments {
			if a.TeamID == t.TeamID {
				members = append(members, string(a.DeviceID))
			}
		}
		fmt.Fprintf(os.Stderr, "  %s  %q  created %s  devices %d",
			t.TeamID, t.Name, t.CreatedAt.Local().Format(time.RFC3339), len(members))
		if len(members) > 0 {
			fmt.Fprintf(os.Stderr, " (%s)", strings.Join(members, ", "))
		}
		fmt.Fprintln(os.Stderr)
	}
	return nil
}

func runTeamRemove(args []string) error {
	fs := flag.NewFlagSet("team remove", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("account-passphrase", "", "passphrase for the account file (for scripting)")
	teamID := fs.String("team-id", "", "the team's stable TeamID")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if *teamID == "" {
		return ExitError{Code: 2, Err: errors.New("--team-id is required")}
	}
	dir, _, st, err := loadAccountForTeam(*state, *pass)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if st.findTeam(*teamID) == nil {
		return ExitError{Code: 1, Err: fmt.Errorf("no team %s in %s (cmesh team list)", *teamID, dir)}
	}
	teams := st.Teams[:0]
	for _, t := range st.Teams {
		if t.TeamID != *teamID {
			teams = append(teams, t)
		}
	}
	st.Teams = teams
	// Removing a team removes its assignments too: a device left behind
	// would reference a team that no longer exists, and the honest state
	// is 未归属.
	assigns := st.Assignments[:0]
	for _, a := range st.Assignments {
		if a.TeamID != *teamID {
			assigns = append(assigns, a)
		}
	}
	st.Assignments = assigns
	if err := validateBounds(st); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if err := st.save(teamStorePath(dir)); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	fmt.Fprintf(os.Stderr, "team %s removed; its devices are now 未归属 (unassigned)\n", *teamID)
	fmt.Fprintln(os.Stderr, "  the anchor picks this up on its next teams.json reload")
	return nil
}

func runTeamAssignDevice(args []string) error {
	fs := flag.NewFlagSet("team assign-device", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("account-passphrase", "", "passphrase for the account file (for scripting)")
	teamID := fs.String("team-id", "", "the team's stable TeamID")
	device := fs.String("device", "", "the device ID to place into the team")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if *teamID == "" || *device == "" {
		return ExitError{Code: 2, Err: errors.New("--team-id and --device are both required")}
	}
	dir, acc, st, err := loadAccountForTeam(*state, *pass)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if st.findTeam(*teamID) == nil {
		return ExitError{Code: 1, Err: fmt.Errorf("no team %s in %s (cmesh team list)", *teamID, dir)}
	}
	// One team per device in this MVP (single-layer grouping, no
	// multi-membership): a re-assignment moves the device.
	for _, a := range st.Assignments {
		if a.DeviceID == identity.DeviceID(*device) && a.TeamID != *teamID {
			fmt.Fprintf(os.Stderr, "note: device %s was in team %s; moving it to %s\n", *device, a.TeamID, *teamID)
		}
	}
	assigns := st.Assignments[:0]
	for _, a := range st.Assignments {
		if a.DeviceID != identity.DeviceID(*device) {
			assigns = append(assigns, a)
		}
	}
	st.Assignments = assigns
	ta := &identity.TeamAssignment{
		Version:    identity.TeamAssignmentVersion,
		TeamID:     *teamID,
		AccountPub: acc.PublicKey(),
		DeviceID:   identity.DeviceID(*device),
		IssuedAt:   time.Now().UTC(),
	}
	if err := acc.SignTeamAssignment(ta); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if err := ta.Verify(); err != nil {
		return ExitError{Code: 1, Err: fmt.Errorf("signed assignment failed its own verification: %w", err)}
	}
	st.Assignments = append(st.Assignments, ta)
	if err := validateBounds(st); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	if err := st.save(teamStorePath(dir)); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	fmt.Fprintf(os.Stderr, "device %s assigned to team %s (%s)\n", *device, st.findTeam(*teamID).Name, *teamID)
	fmt.Fprintln(os.Stderr, "  the anchor verifies this signature when it reloads teams.json — a hand-edited file cannot inject membership")
	return nil
}

func runTeamRemoveDevice(args []string) error {
	fs := flag.NewFlagSet("team remove-device", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	state := fs.String("state", "", "state directory (default ~/.cmesh)")
	pass := fs.String("account-passphrase", "", "passphrase for the account file (for scripting)")
	teamID := fs.String("team-id", "", "the team's stable TeamID")
	device := fs.String("device", "", "the device ID to remove from the team")
	if err := fs.Parse(args); err != nil {
		return ExitError{Code: 2, Err: err}
	}
	if *device == "" {
		return ExitError{Code: 2, Err: errors.New("--device is required")}
	}
	dir, _, st, err := loadAccountForTeam(*state, *pass)
	if err != nil {
		return ExitError{Code: 1, Err: err}
	}
	found := false
	assigns := st.Assignments[:0]
	for _, a := range st.Assignments {
		if a.DeviceID == identity.DeviceID(*device) && (*teamID == "" || a.TeamID == *teamID) {
			found = true
			continue
		}
		assigns = append(assigns, a)
	}
	if !found {
		return ExitError{Code: 1, Err: fmt.Errorf("device %s has no assignment in %s%s", *device, teamStorePath(dir), matchHint(*teamID))}
	}
	st.Assignments = assigns
	if err := st.save(teamStorePath(dir)); err != nil {
		return ExitError{Code: 1, Err: err}
	}
	fmt.Fprintf(os.Stderr, "device %s removed from team; it is now 未归属 (unassigned)\n", *device)
	fmt.Fprintln(os.Stderr, "  the anchor picks this up on its next teams.json reload")
	return nil
}

func matchHint(teamID string) string {
	if teamID != "" {
		return " for team " + teamID
	}
	return ""
}
