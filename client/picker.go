package main

import "errors"

// errNoNativePicker means the desktop offers no system file dialog, so the
// caller should fall back to the built-in one.
var errNoNativePicker = errors.New("no system file dialog is available")

type pickKind int

const (
	pickMedia pickKind = iota
	pickProgram
)

func (k pickKind) title() string {
	if k == pickProgram {
		return "Select the mpv executable"
	}
	return "Select a video or audio file"
}

var mediaPatterns = []string{
	"*.mp4", "*.mkv", "*.webm", "*.avi", "*.mov", "*.m4v", "*.wmv", "*.flv",
	"*.ts", "*.m2ts", "*.mpg", "*.mpeg", "*.mp3", "*.m4a", "*.flac", "*.ogg", "*.opus", "*.wav",
}
