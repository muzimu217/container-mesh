// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package selfupdate

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
)

// CheckFormat reports whether the file is an executable image for the
// platform this process runs on — the right container (ELF, Mach-O, PE)
// and the right machine.
//
// It is a check on BYTES, not a run: the downloaded binary is not
// executed here. What it catches is a release whose asset for this
// platform is not one (a mis-built or mis-named artefact), which the
// digest alone cannot — a digest only says "this is the file the
// release lists".
//
// Every platform the release matrix covers is checked. A platform this
// code does not know (a GOOS/GOARCH outside the matrix) is not checked
// and not refused: the build would not have been produced for it.
func CheckFormat(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var head [64]byte
	n, err := f.ReadAt(head[:], 0)
	if err != nil && n == 0 {
		return err
	}
	want, known := machineCodes[runtime.GOOS+"/"+runtime.GOARCH]
	if !known {
		return nil
	}
	switch runtime.GOOS {
	case "linux":
		if n < 20 || string(head[:4]) != "\x7fELF" {
			return errors.New("not a Linux ELF executable")
		}
		if head[4] != 2 {
			return errors.New("a 32-bit ELF executable (this machine is 64-bit)")
		}
		if got := binary.LittleEndian.Uint16(head[18:20]); uint32(got) != want {
			return fmt.Errorf("an ELF executable for machine 0x%x, not this machine's (0x%x)", got, want)
		}
		return nil
	case "darwin":
		if n < 8 {
			return errors.New("not a macOS executable")
		}
		magic := binary.LittleEndian.Uint32(head[0:4])
		const macho64LE = 0xfeedfacf
		if magic != macho64LE {
			return errors.New("not a 64-bit macOS Mach-O executable")
		}
		if got := binary.LittleEndian.Uint32(head[4:8]); got != want {
			return fmt.Errorf("a Mach-O executable for cpu type 0x%x, not this machine's (0x%x)", got, want)
		}
		return nil
	case "windows":
		if n < 64 || head[0] != 'M' || head[1] != 'Z' {
			return errors.New("not a Windows executable")
		}
		off := int(binary.LittleEndian.Uint32(head[60:64]))
		if off <= 0 || off > 1<<20 {
			return errors.New("a Windows executable whose PE header offset is out of range")
		}
		var pe [6]byte
		if _, err := f.ReadAt(pe[:], int64(off)); err != nil {
			return errors.New("a Windows executable without a PE header")
		}
		if string(pe[:4]) != "PE\x00\x00" {
			return errors.New("a Windows executable without a PE header")
		}
		if got := binary.LittleEndian.Uint16(pe[4:6]); got != uint16(want) {
			return fmt.Errorf("a PE executable for machine 0x%x, not this machine's (0x%x)", got, want)
		}
		return nil
	}
	return nil
}

// machineCodes are the release matrix's machines: e_machine for ELF,
// cputype for Mach-O, the PE machine — by GOOS/GOARCH.
var machineCodes = map[string]uint32{
	"linux/amd64":   0x3E,
	"linux/arm64":   0xB7,
	"darwin/amd64":  0x01000007,
	"darwin/arm64":  0x0100000C,
	"windows/amd64": 0x8664,
	"windows/arm64": 0xAA64,
}
