package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// resolveMPV picks the mpv binary: the user's choice, then a portable copy next
// to the app, then PATH.
func resolveMPV(customPath string) (string, error) {
	if customPath != "" {
		if !isFile(customPath) {
			return "", fmt.Errorf("mpv path is not a file: %s", customPath)
		}
		return filepath.Abs(customPath)
	}

	name := "mpv"
	if runtime.GOOS == "windows" {
		name = "mpv.exe"
	}

	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, p := range []string{
			filepath.Join(dir, name),
			filepath.Join(dir, "mpv", name),
			filepath.Join(dir, "bin", name),
		} {
			if isFile(p) {
				return p, nil
			}
		}
	}

	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}

	return "", errors.New("mpv was not found; place it next to the app or select it manually")
}
