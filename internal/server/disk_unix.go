//go:build !windows

package server

import "golang.org/x/sys/unix"

// freeDisk returns the bytes available to the server on the disk holding path.
func freeDisk(path string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
