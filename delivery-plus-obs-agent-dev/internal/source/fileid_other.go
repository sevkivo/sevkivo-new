//go:build !unix

package source

import "os"

// inodeOf is unavailable on this platform; checkpoints then match on offset only.
func inodeOf(os.FileInfo) uint64 { return 0 }
