//go:build !unix

package cli

// alignOwnerToRoster is a no-op on platforms without unix file ownership:
// the file keeps the caller's own identity, which on a non-unix anchor is
// the service identity anyway.
func alignOwnerToRoster(path, rosterPath string) {}
