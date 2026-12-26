package main

import "strings"

// An invite link is the server's web page with the room code after "#". It opens
// the web remote in a browser and fills both fields when pasted into the app.

func inviteLink(workerURL, room string) (string, error) {
	endpoint, err := roomEndpoint(workerURL, room)
	if err != nil {
		return "", err
	}
	base := strings.TrimSuffix(endpoint, "/room/"+room)
	return "http" + strings.TrimPrefix(base, "ws") + "/#" + room, nil
}

func parseInvite(text string) (workerURL, room string, ok bool) {
	workerURL, room, ok = strings.Cut(strings.TrimSpace(text), "#")
	if !ok || !strings.Contains(workerURL, "://") || !roomPattern.MatchString(room) {
		return "", "", false
	}
	return strings.TrimRight(workerURL, "/"), room, true
}
