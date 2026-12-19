// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"testing"
)

// TestTheAccountKeyFlagReadsBothLinesOfAccountShow pins what the help of
// --account-pub promises, at the function that implements it: the account
// key is accepted in base64 and in hex, and the two forms of one key
// decode to the same bytes. The end-to-end half is
// TestTheAnchorTakesTheBase64LineOfAccountShow.
func TestTheAccountKeyFlagReadsBothLinesOfAccountShow(t *testing.T) {
	t.Parallel()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// The two encodings are the ones `account show` prints.
	forms := map[string]string{
		"pubkey.b64": base64.StdEncoding.EncodeToString(pub),
		"pubkey.hex": hex.EncodeToString(pub),
	}
	for name, s := range forms {
		raw, err := parsePubKeyString(s)
		if err != nil {
			t.Fatalf("the %s form is refused: %v", name, err)
		}
		if !bytes.Equal(raw, pub) {
			t.Fatalf("the %s form decodes to another key: %x, want %x", name, raw, pub)
		}
	}
	// The whitespace a shell capture leaves around a value is not part of
	// the key.
	if raw, err := parsePubKeyString("  " + forms["pubkey.b64"] + "\n"); err != nil || !bytes.Equal(raw, pub) {
		t.Fatalf("the base64 form with whitespace around it: raw %x, err %v", raw, err)
	}
	// A value that parses but is not an ed25519 key is refused in both
	// encodings: it must never be pinned as the account.
	short := pub[:31]
	for name, s := range map[string]string{
		"base64": base64.StdEncoding.EncodeToString(short),
		"hex":    hex.EncodeToString(short),
	} {
		if _, err := parsePubKeyString(s); err == nil {
			t.Fatalf("a %s value that decodes to %d bytes is accepted", name, len(short))
		}
	}
}
