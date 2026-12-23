//go:build linux

package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/rymdport/portal/filechooser"
)

// pickFile shows the desktop's own file dialog. It tries the XDG desktop portal
// (GNOME, KDE and others), then kdialog or zenity. It returns "" on cancel.
func pickFile(kind pickKind) (string, error) {
	uris, err := filechooser.OpenFile("", kind.title(), &filechooser.OpenFileOptions{})
	if err == nil {
		if len(uris) == 0 {
			return "", nil
		}
		return pathFromURI(uris[0])
	}

	tools := []string{"zenity", "kdialog"}
	if strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "KDE") {
		tools = []string{"kdialog", "zenity"}
	}
	for _, tool := range tools {
		bin, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		args := []string{"--file-selection", "--title=" + kind.title()}
		if tool == "kdialog" {
			args = []string{"--title", kind.title(), "--getopenfilename", "."}
		}
		out, err := exec.Command(bin, args...).Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "", nil // cancelled
		}
		if err != nil {
			continue
		}
		return strings.TrimRight(string(out), "\n"), nil
	}
	return "", errNoNativePicker
}

// pathFromURI decodes a file:// URI, including spaces and non-ASCII names.
func pathFromURI(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme != "file" {
		return "", errors.New("only local files are supported")
	}
	return u.Path, nil
}
