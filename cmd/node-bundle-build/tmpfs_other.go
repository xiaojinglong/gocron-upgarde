//go:build !linux

package main

func onTmpfs(string) bool { return false }
