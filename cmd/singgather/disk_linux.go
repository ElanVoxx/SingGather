package main

import "golang.org/x/sys/unix"

func disk() (uint64, uint64) {
	var st unix.Statfs_t
	if unix.Statfs(".", &st) != nil {
		return 0, 0
	}
	return st.Blocks * uint64(st.Bsize), (st.Blocks - st.Bfree) * uint64(st.Bsize)
}
