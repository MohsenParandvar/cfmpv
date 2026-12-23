package main

// mpvArgs builds the command line. "--" keeps a media name that starts with
// "-" from being read as an mpv option.
func mpvArgs(ipcAddr, media string, extra []string) []string {
	args := []string{
		"--idle=yes",
		"--force-window=yes",
		"--keep-open=yes", // stay on the last frame so viewers can seek back
		"--input-ipc-server=" + ipcAddr,
	}
	args = append(args, extra...)
	return append(args, "--", media)
}
