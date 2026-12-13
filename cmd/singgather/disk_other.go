//go:build !linux

package main

func disk() (uint64, uint64) { return 0, 0 }
