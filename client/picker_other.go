//go:build !linux

package main

import (
	"errors"
	"runtime"

	"github.com/ncruces/zenity"
)

// pickFile shows the operating system's own file dialog (on Windows, the
// Explorer dialog). It returns "" if the user cancels.
func pickFile(kind pickKind) (string, error) {
	opts := []zenity.Option{zenity.Title(kind.title())}
	switch {
	case kind == pickMedia:
		opts = append(opts, zenity.FileFilters{
			{Name: "Media files", Patterns: mediaPatterns, CaseFold: true},
			{Name: "All files", Patterns: []string{"*"}},
		})
	case runtime.GOOS == "windows":
		opts = append(opts, zenity.FileFilters{{Name: "Programs", Patterns: []string{"*.exe", "*.com"}, CaseFold: true}})
	}
	path, err := zenity.SelectFile(opts...)
	if errors.Is(err, zenity.ErrCanceled) {
		return "", nil
	}
	return path, err
}
