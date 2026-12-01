//go:build !windows

package service

import "syscall"

// freeSpace is the space left where dir is (false: it can't be told).
func freeSpace(dir string) (int64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}
