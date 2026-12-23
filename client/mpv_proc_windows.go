//go:build windows

package main

import (
	"fmt"
	"os/exec"
	"syscall"
)

func ipcAddress(room string) string {
	return fmt.Sprintf(`\\.\pipe\mpvsync-%s`, room)
}

func buildMPVCmd(mpvBin, ipcAddr, media string) *exec.Cmd {
	cmd := exec.Command(
		mpvBin,
		"--idle=yes",
		"--force-window=yes",
		"--input-ipc-server="+ipcAddr,
		media,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}