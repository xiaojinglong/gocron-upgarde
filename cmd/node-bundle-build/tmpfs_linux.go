package main

import "syscall"

func onTmpfs(path string) bool {
	var stat syscall.Statfs_t
	const tmpfsMagic = 0x01021994
	return syscall.Statfs(path, &stat) == nil && stat.Type == tmpfsMagic
}
