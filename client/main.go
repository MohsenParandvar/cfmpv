package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func main() {
	a := app.NewWithID("com.cfmpv.client")
	a.Settings().SetTheme(appTheme{theme.DefaultTheme()})
	w := a.NewWindow("MPV Sync")

	prefs := a.Preferences()

	workerEntry := widget.NewEntry()
	workerEntry.SetPlaceHolder("Server address or invite link")
	workerEntry.SetText(prefs.StringWithFallback("worker_url", ""))

	roomEntry := widget.NewEntry()
	roomEntry.SetPlaceHolder("e.g. movie-night")
	roomEntry.SetText(prefs.StringWithFallback("room_id", "default-room"))

	// An invite link in either field fills in both.
	applyInvite := func(text string) {
		if server, room, ok := parseInvite(text); ok {
			workerEntry.SetText(server)
			roomEntry.SetText(room)
		}
	}
	// onPaste reacts when many characters arrive at once, so that typing a link
	// by hand is not split after the first letter of the room code.
	onPaste := func(e *widget.Entry) {
		length := len(e.Text)
		e.OnChanged = func(text string) {
			pasted := len(text)-length > 1
			length = len(text)
			if pasted {
				applyInvite(text)
			}
		}
	}
	onPaste(workerEntry)
	onPaste(roomEntry)

	mediaEntry := widget.NewEntry()
	mediaEntry.SetPlaceHolder("Choose a file or paste an HTTP/HTTPS link")

	mpvEntry := widget.NewEntry()
	mpvEntry.SetPlaceHolder("Leave empty to find mpv automatically")
	mpvEntry.SetText(prefs.StringWithFallback("mpv_path", ""))

	statusLabel := widget.NewLabel("")
	statusLabel.Truncation = fyne.TextTruncateEllipsis
	statusIcon := widget.NewIcon(theme.InfoIcon())
	setStatus := statusLabel.SetText
	setStatus("Ready")

	// The running session. These are only touched on the UI goroutine.
	var (
		session *Session
		cancel  context.CancelFunc
		done    chan struct{}
	)

	var launchBtn, stopBtn, resyncBtn *widget.Button
	running := func(on bool) {
		if on {
			launchBtn.Disable()
			stopBtn.Enable()
			resyncBtn.Enable()
			statusIcon.SetResource(theme.MediaPlayIcon())
		} else {
			launchBtn.Enable()
			stopBtn.Disable()
			resyncBtn.Disable()
			statusIcon.SetResource(theme.InfoIcon())
		}
	}

	launchBtn = widget.NewButtonWithIcon("Start and sync", theme.MediaPlayIcon(), func() {
		applyInvite(workerEntry.Text)
		applyInvite(roomEntry.Text)
		cfg := Config{
			WorkerURL: strings.TrimSpace(workerEntry.Text),
			Room:      strings.TrimSpace(roomEntry.Text),
			Media:     strings.TrimSpace(mediaEntry.Text),
			MPVPath:   strings.TrimSpace(mpvEntry.Text),
		}
		if cfg.WorkerURL == "" || cfg.Room == "" || cfg.Media == "" {
			dialog.ShowInformation("Missing information", "Enter the server address, the room code and a file or link.", w)
			return
		}

		prefs.SetString("worker_url", cfg.WorkerURL)
		prefs.SetString("room_id", cfg.Room)
		prefs.SetString("mpv_path", cfg.MPVPath)

		ctx, c := context.WithCancel(context.Background())
		cancel = c
		finished := make(chan struct{})
		done = finished
		session = NewSession(cfg, func(st string) {
			fyne.Do(func() {
				if ctx.Err() == nil {
					setStatus(st)
				}
			})
		})
		running(true)

		go func(s *Session) {
			err := s.Run(ctx)
			c()
			close(finished)
			fyne.Do(func() {
				if session != s {
					return
				}
				session = nil
				running(false)
				setStatus("Stopped")
				if err != nil {
					dialog.ShowError(err, w)
				}
			})
		}(session)
	})

	// stop cancels the session and waits until mpv is gone.
	stop := func() {
		if cancel != nil {
			cancel()
			<-done
		}
	}

	stopBtn = widget.NewButtonWithIcon("Stop", theme.MediaStopIcon(), func() {
		if cancel != nil {
			cancel()
			setStatus("Stopping...")
		}
	})
	resyncBtn = widget.NewButtonWithIcon("Resync", theme.ViewRefreshIcon(), func() {
		if session != nil {
			session.Resync()
		}
	})
	launchBtn.Importance = widget.HighImportance
	running(false)

	// browse opens the system file dialog without freezing the window.
	browse := func(kind pickKind, target *widget.Entry) *widget.Button {
		var btn *widget.Button
		btn = widget.NewButtonWithIcon("Browse", theme.FolderOpenIcon(), func() {
			btn.Disable()
			go func() {
				path, err := pickFile(kind)
				fyne.Do(func() {
					btn.Enable()
					switch {
					case errors.Is(err, errNoNativePicker):
						showFallbackPicker(w, target)
					case err != nil:
						dialog.ShowError(err, w)
					case path != "":
						target.SetText(path)
					}
				})
			}()
		})
		return btn
	}

	// A random code is much harder to guess than a typed one.
	randomBtn := widget.NewButtonWithIcon("Random", theme.ViewRefreshIcon(), func() {
		if session == nil {
			b := make([]byte, 6)
			_, _ = rand.Read(b)
			roomEntry.SetText(hex.EncodeToString(b))
		}
	})
	var inviteBtn *widget.Button
	inviteBtn = widget.NewButtonWithIcon("Copy invite", theme.ContentCopyIcon(), func() {
		applyInvite(workerEntry.Text)
		link, err := inviteLink(workerEntry.Text, strings.TrimSpace(roomEntry.Text))
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		a.Clipboard().SetContent(link)
		setStatus("Invite link copied")
	})
	deployBtn := widget.NewButtonWithIcon("Deploy mine", theme.UploadIcon(), func() {
		showDeploy(a, w, func(url string) {
			workerEntry.SetText(url)
			prefs.SetString("worker_url", url)
		})
	})

	room := widget.NewCard("", "Room", container.NewVBox(
		widget.NewForm(
			widget.NewFormItem("Server", container.NewBorder(nil, nil, nil, deployBtn, workerEntry)),
			widget.NewFormItem("Room code", container.NewBorder(nil, nil, nil, randomBtn, roomEntry)),
		),
		inviteBtn,
	))
	video := widget.NewCard("", "Video", container.NewVBox(
		container.NewBorder(nil, nil, nil, browse(pickMedia, mediaEntry), mediaEntry),
		widget.NewAccordion(widget.NewAccordionItem("Advanced: custom mpv path",
			container.NewBorder(nil, nil, nil, browse(pickProgram, mpvEntry), mpvEntry))),
	))

	content := container.NewVBox(
		room,
		video,
		container.NewGridWithColumns(3, launchBtn, resyncBtn, stopBtn),
		widget.NewSeparator(),
		container.NewBorder(nil, nil, statusIcon, nil, statusLabel),
	)

	w.SetContent(container.NewPadded(content))
	w.Resize(fyne.NewSize(600, content.MinSize().Height))
	w.SetOnClosed(stop)
	w.ShowAndRun()
}

// showFallbackPicker is used only when the system has no file dialog.
func showFallbackPicker(w fyne.Window, target *widget.Entry) {
	dialog.ShowFileOpen(func(rc fyne.URIReadCloser, err error) {
		if err == nil && rc != nil {
			target.SetText(rc.URI().Path())
			_ = rc.Close()
		}
	}, w)
}
