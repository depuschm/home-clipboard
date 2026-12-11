//go:build linux || darwin || freebsd

package main

import "syscall"

// diskFree returns the free space for the folder, in bytes.
func diskFree(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return -1
	}
	return int64(uint64(st.Bavail) * uint64(st.Bsize))
}
