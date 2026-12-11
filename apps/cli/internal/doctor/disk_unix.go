//go:build !windows

package doctor

import "golang.org/x/sys/unix"

// freeDisk is the space available to unprivileged users on path's filesystem.
func freeDisk(path string) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil //nolint:gosec,unconvert // field types differ by OS
}
