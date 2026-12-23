package main

import (
	"math"
	"os"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

func main() {
	a := app.NewWithID("com.cfmpv.client")
	w := a.NewWindow("MPV Sync")
	w.Resize(fyne.NewSize(520, 320))

	prefs := a.Preferences()

	workerEntry := widget.NewEntry()
	workerEntry.SetPlaceHolder("wss://your-worker.workers.dev")
	workerEntry.SetText(prefs.StringWithFallback("worker_url", ""))

	roomEntry := widget.NewEntry()
	roomEntry.SetPlaceHolder("کد اتاق مثلاً movie-night")
	roomEntry.SetText(prefs.StringWithFallback("room_id", "default-room"))

	mediaEntry := widget.NewEntry()
	mediaEntry.SetPlaceHolder("مسیر فایل لوکال یا لینک مستقیم HTTP/HTTPS")

	mpvEntry := widget.NewEntry()
	mpvEntry.SetPlaceHolder("اختیاری: مسیر mpv / mpv.exe پورتابل")
	mpvEntry.SetText(prefs.StringWithFallback("mpv_path", ""))

	statusLabel := widget.NewLabel("وضعیت: آماده")

	var (
		mpvCtrl     *MPVController
		syncClient  *SyncClient
		lastTime    atomic.Uint64
		lastPaused  atomic.Bool
		lastSeekEvt time.Time
	)

	pickFileBtn := widget.NewButton("انتخاب فایل", func() {
		dialog.ShowFileOpen(func(rc fyne.URIReadCloser, err error) {
			if err == nil && rc != nil {
				mediaEntry.SetText(rc.URI().Path())
				_ = rc.Close()
			}
		}, w)
	})

	pickMPVBtn := widget.NewButton("فایل mpv", func() {
		dialog.ShowFileOpen(func(rc fyne.URIReadCloser, err error) {
			if err == nil && rc != nil {
				mpvEntry.SetText(rc.URI().Path())
				_ = rc.Close()
			}
		}, w)
	})

	var launchBtn *widget.Button
	var stopBtn *widget.Button

	stopAll := func() {
		if syncClient != nil {
			syncClient.Close()
			syncClient = nil
		}
		if mpvCtrl != nil {
			mpvCtrl.Stop()
			mpvCtrl = nil
		}
		statusLabel.SetText("وضعیت: متوقف شد")
		launchBtn.Enable()
		stopBtn.Disable()
	}

	launchBtn = widget.NewButton("شروع و سینک", func() {
		workerURL := workerEntry.Text
		room := roomEntry.Text
		media := mediaEntry.Text
		customMPV := mpvEntry.Text

		if workerURL == "" || room == "" || media == "" {
			dialog.ShowInformation("ناقص", "آدرس Worker، کد اتاق و فایل/لینک را وارد کنید.", w)
			return
		}

		prefs.SetString("worker_url", workerURL)
		prefs.SetString("room_id", room)
		prefs.SetString("mpv_path", customMPV)

		mpvBin, err := resolveMPV(customMPV)
		if err != nil {
			dialog.ShowError(err, w)
			return
		}

		launchBtn.Disable()
		stopBtn.Enable()

		syncClient = NewSyncClient(
			func(msg SyncMessage) {
				if mpvCtrl == nil {
					return
				}
				syncClient.SuppressLocalFor(600 * time.Millisecond)
				switch msg.Action {
				case "pause":
					lastPaused.Store(msg.Paused)
					_ = mpvCtrl.SetPause(msg.Paused)
				case "seek":
					lastTime.Store(math.Float64bits(msg.Time))
					_ = mpvCtrl.Seek(msg.Time)
				case "state":
					lastPaused.Store(msg.Paused)
					lastTime.Store(math.Float64bits(msg.Time))
					_ = mpvCtrl.SetPause(msg.Paused)
					_ = mpvCtrl.Seek(msg.Time)
				}
			},
			func(st string) {
				fyne.Do(func() { statusLabel.SetText("وضعیت: " + st) })
			},
		)

		if err := syncClient.Connect(workerURL, room); err != nil {
			dialog.ShowError(err, w)
			stopAll()
			return
		}

		mpvCtrl = NewMPVController(mpvBin, ipcAddress(room), func(ev MPVEvent) {
			if ev.Event != "property-change" || syncClient == nil || syncClient.IsSuppressed() {
				return
			}
			switch ev.Name {
			case "pause":
				if p, ok := ev.Data.(bool); ok && p != lastPaused.Load() {
					lastPaused.Store(p)
					cur := math.Float64frombits(lastTime.Load())
					syncClient.Send(SyncMessage{Action: "pause", Paused: p, Time: cur})
				}
			case "time-pos":
				if t, ok := ev.Data.(float64); ok {
					prev := math.Float64frombits(lastTime.Load())
					lastTime.Store(math.Float64bits(t))
					// پرش ناگهانی بیشتر از ۲ ثانیه را seek محسوب می‌کنیم
					if math.Abs(t-prev) > 2.0 && time.Since(lastSeekEvt) > 500*time.Millisecond {
						lastSeekEvt = time.Now()
						syncClient.Send(SyncMessage{Action: "seek", Time: t, Paused: lastPaused.Load()})
					}
				}
			}
		})

		if _, err := os.Stat(media); err != nil {
			// اگر فایل لوکال نبود، فرض را روی لینک مستقیم می‌گذاریم
		}

		if err := mpvCtrl.Start(media); err != nil {
			dialog.ShowError(err, w)
			stopAll()
		}
	})

	stopBtn = widget.NewButton("توقف", stopAll)
	stopBtn.Disable()

	form := container.NewVBox(
		widget.NewLabel("آدرس Cloudflare Worker:"),
		workerEntry,
		widget.NewLabel("کد اتاق (Room):"),
		roomEntry,
		widget.NewLabel("فایل لوکال یا لینک مستقیم:"),
		container.NewBorder(nil, nil, nil, pickFileBtn, mediaEntry),
		widget.NewLabel("مسیر mpv پورتابل (اختیاری):"),
		container.NewBorder(nil, nil, nil, pickMPVBtn, mpvEntry),
		container.NewGridWithColumns(2, launchBtn, stopBtn),
		statusLabel,
	)

	w.SetContent(container.NewPadded(form))
	w.SetOnClosed(stopAll)
	w.ShowAndRun()
}