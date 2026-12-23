//go:build windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"os/exec"
	"syscall"
	"time"

	"github.com/Microsoft/go-winio"
)

const createNoWindow = 0x08000000

func newIPCAddress() (string, func(), error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	return `\\.\pipe\cfmpv-` + hex.EncodeToString(b), func() {}, nil
}

func dialMPV(addr string) (net.Conn, error) {
	timeout := 500 * time.Millisecond
	return winio.DialPipe(addr, &timeout)
}

func buildMPVCmd(mpvBin, ipcAddr, media string, extra []string) *exec.Cmd {
	cmd := exec.Command(mpvBin, mpvArgs(ipcAddr, media, extra)...)
	// Suppress a console window only. HideWindow would also hide the video window.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd
}
