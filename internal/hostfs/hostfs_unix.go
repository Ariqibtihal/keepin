//go:build !windows

package hostfs

import (
	"os"

	"golang.org/x/sys/unix"
)

// FreeSpace returns the bytes available to the user on dir's volume.
func FreeSpace(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// Hide does nothing: a job's folder has a name that begins with a dot, which
// is what hides it here.
func Hide(string) {}

// Replace moves src over dst.
func Replace(src, dst string) error { return os.Rename(src, dst) }

// PlaysH265 reports true: only Windows sells that decoder apart.
func PlaysH265() bool { return true }
