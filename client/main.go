package main

import (
	"context"
	"errors"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

func main() {
	a := app.NewWithID("com.cfmpv.client")
	w := a.NewWindow("MPV Sync")
	w.Resize(fyne.NewSize(560, 360))

	prefs := a.Preferences()

	workerEntry := widget.NewEntry()
	workerEntry.SetPlaceHolder("wss://your-worker.workers.dev")
	workerEntry.SetText(prefs.StringWithFallback("worker_url", ""))

	roomEntry := widget.NewEntry()
	roomEntry.SetPlaceHolder("Room code, e.g. movie-night")
	roomEntry.SetText(prefs.StringWithFallback("room_id", "default-room"))

	mediaEntry := widget.NewEntry()
	mediaEntry.SetPlaceHolder("Local file path or direct HTTP/HTTPS link")

	mpvEntry := widget.NewEntry()
	mpvEntry.SetPlaceHolder("Optional: path to a portable mpv / mpv.exe")
	mpvEntry.SetText(prefs.StringWithFallback("mpv_path", ""))

	statusLabel := widget.NewLabel("")
	statusLabel.Wrapping = fyne.TextWrapWord
	setStatus := func(s string) { statusLabel.SetText("Status: " + s) }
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
		} else {
			launchBtn.Enable()
			stopBtn.Disable()
			resyncBtn.Disable()
		}
	}

	launchBtn = widget.NewButton("Start and sync", func() {
		cfg := Config{
			WorkerURL: strings.TrimSpace(workerEntry.Text),
			Room:      strings.TrimSpace(roomEntry.Text),
			Media:     strings.TrimSpace(mediaEntry.Text),
			MPVPath:   strings.TrimSpace(mpvEntry.Text),
		}
		if cfg.WorkerURL == "" || cfg.Room == "" || cfg.Media == "" {
			dialog.ShowInformation("Missing information", "Enter the Worker URL, the room code and a file or link.", w)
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

	stopBtn = widget.NewButton("Stop", func() {
		if cancel != nil {
			cancel()
			setStatus("Stopping...")
		}
	})
	resyncBtn = widget.NewButton("Resync", func() {
		if session != nil {
			session.Resync()
		}
	})
	running(false)

	// browse opens the system file dialog without freezing the window.
	browse := func(kind pickKind, target *widget.Entry) *widget.Button {
		var btn *widget.Button
		btn = widget.NewButton("Browse...", func() {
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

	form := container.NewVBox(
		widget.NewLabel("Cloudflare Worker URL:"),
		workerEntry,
		widget.NewLabel("Room code:"),
		roomEntry,
		widget.NewLabel("Local file or direct link:"),
		container.NewBorder(nil, nil, nil, browse(pickMedia, mediaEntry), mediaEntry),
		widget.NewLabel("Portable mpv path (optional):"),
		container.NewBorder(nil, nil, nil, browse(pickProgram, mpvEntry), mpvEntry),
		container.NewGridWithColumns(3, launchBtn, resyncBtn, stopBtn),
		statusLabel,
	)

	w.SetContent(container.NewPadded(form))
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
