//go:build unix

package source

import (
	"os"
	"syscall"
)

// inodeOf identifies a file across renames, so a checkpoint is only reused
// for the file it was taken from.
func inodeOf(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}
