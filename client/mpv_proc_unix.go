//go:build !windows

package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
)

func ipcAddress(room string) string {
	return filepath.Join("/tmp", fmt.Sprintf("mpvsync-%s.sock", room))
}

func buildMPVCmd(mpvBin, ipcAddr, media string) *exec.Cmd {
	return exec.Command(
		mpvBin,
		"--idle=yes",
		"--force-window=yes",
		"--input-ipc-server="+ipcAddr,
		media,
	)
}