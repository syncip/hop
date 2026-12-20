//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// fixOwnership hands files that root created in the data directory back to the
// directory's owner (the service user), so the server can still write them.
func fixOwnership(dataDir string) {
	if dataDir == "" || os.Geteuid() != 0 {
		return
	}
	fi, err := os.Stat(dataDir)
	if err != nil {
		return
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return
	}
	_ = filepath.Walk(dataDir, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			_ = os.Lchown(p, int(st.Uid), int(st.Gid))
		}
		return nil
	})
}
