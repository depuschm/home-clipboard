//go:build !linux && !darwin && !freebsd && !windows

package main

func diskFree(string) int64 { return -1 }
