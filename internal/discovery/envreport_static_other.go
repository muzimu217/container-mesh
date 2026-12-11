//go:build !linux && !darwin

package discovery

// Static hardware spec readers for platforms without a supported source
// (Windows and the rest). Both return 0 = "not readable here", which the
// caller's omitempty field turns into an ABSENT key — on these platforms
// the report simply carries no hostname-less spec rows rather than
// invented values.
//
// (Hostname itself is still collected by CollectEnvReport on every
// platform; only the memory and disk totals have no reader here.)

func memTotalBytes() uint64 { return 0 }

func diskTotalBytes(path string) uint64 { return 0 }
