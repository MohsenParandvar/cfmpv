//go:build !windows

package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
)

// newIPCAddress returns a socket path inside a private (0700) directory, so
// other users cannot reach it and two instances never collide.
func newIPCAddress() (string, func(), error) {
	dir, err := os.MkdirTemp("", "cfmpv-")
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(dir, "mpv.sock"), func() { _ = os.RemoveAll(dir) }, nil
}

func dialMPV(addr string) (net.Conn, error) { return net.Dial("unix", addr) }

func buildMPVCmd(mpvBin, ipcAddr, media string, extra []string) *exec.Cmd {
	return exec.Command(mpvBin, mpvArgs(ipcAddr, media, extra)...)
}
