package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Config is what the user enters in the window.
type Config struct {
	WorkerURL string
	Room      string
	Media     string
	MPVPath   string
	MPVArgs   []string // extra mpv options, used by tests
}

// validateMedia accepts an existing local file or a direct HTTP(S) link.
func validateMedia(media string) error {
	if scheme, _, ok := strings.Cut(media, "://"); ok {
		if s := strings.ToLower(scheme); s != "http" && s != "https" {
			return fmt.Errorf("only http and https links are supported, not %q", scheme)
		}
		return nil
	}
	if !isFile(media) {
		return fmt.Errorf("file not found: %s", media)
	}
	return nil
}

// Session is one "watch together" run. All state is owned by the Run goroutine.
type Session struct {
	cfg    Config
	status func(string)
	resync chan struct{}
	onIPC  func(addr string) // test hook
}

func NewSession(cfg Config, status func(string)) *Session {
	return &Session{cfg: cfg, status: status, resync: make(chan struct{}, 1)}
}

// Resync asks the running session to jump to the room position.
func (s *Session) Resync() {
	select {
	case s.resync <- struct{}{}:
	default:
	}
}

// Run blocks until ctx is cancelled or mpv is closed. It returns nil in both
// cases and an error if the session could not start.
func (s *Session) Run(ctx context.Context) error {
	endpoint, err := roomEndpoint(s.cfg.WorkerURL, s.cfg.Room)
	if err != nil {
		return err
	}
	if err := validateMedia(s.cfg.Media); err != nil {
		return err
	}
	bin, err := resolveMPV(s.cfg.MPVPath)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	s.status("Connecting...")
	// Connect while mpv starts, so neither waits for the other.
	type dialed struct {
		client *SyncClient
		err    error
	}
	dialing := make(chan dialed, 1)
	go func() {
		c, err := DialRoom(ctx, endpoint)
		dialing <- dialed{c, err}
	}()
	mpv, err := StartMPV(ctx, bin, s.cfg.Media, s.cfg.MPVArgs...)
	if err != nil {
		return ignoreCancel(err)
	}
	defer mpv.Stop()
	conn := <-dialing
	if conn.err != nil {
		return ignoreCancel(conn.err)
	}
	client := conn.client
	if s.onIPC != nil {
		s.onIPC(mpv.ipcAddr)
	}

	engine := NewEngine(mpv, client.Send)
	seeking := false
	connected, peers := false, 0
	report := func() {
		switch {
		case !connected:
			s.status("Connection lost, reconnecting...")
		case peers > 0:
			s.status(fmt.Sprintf("Synced, viewers in room: %d", peers))
		default:
			s.status("Connected")
		}
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-mpv.Exited():
			return nil
		case <-s.resync:
			engine.Resync()
		case ev := <-client.events:
			switch {
			case ev.connected:
				connected = true
				report()
			case ev.disconnected:
				connected, peers = false, 0
				engine.Disconnected()
				report()
			case ev.msg != nil:
				if ev.msg.Action == actionPeers {
					peers = ev.msg.Peers
					report()
				}
				engine.OnRemote(*ev.msg)
			}
		case msg := <-mpv.Messages():
			if msg.RequestID != 0 {
				if msg.Error != "success" {
					continue
				}
				switch v := msg.Data.(type) {
				case bool:
					if msg.RequestID == queryPauseID {
						engine.OnPauseValue(v)
					}
					if msg.RequestID == queryLoadedID && v && !engine.loaded {
						engine.OnFileLoaded()
					}
				case float64:
					if msg.RequestID == queryPosID {
						engine.OnSeekPosition(v)
					}
				}
				continue
			}
			switch msg.Event {
			case "start-file":
				seeking = false
				engine.OnStartFile()
			case "file-loaded":
				engine.OnFileLoaded()
			case "seek":
				seeking = true
			case "playback-restart":
				if seeking {
					seeking = false
					mpv.Query("time-pos")
				}
			case "end-file":
				if msg.Reason == "error" {
					s.status("mpv could not open this file or link")
				}
			case "property-change":
				switch v := msg.Data.(type) {
				case bool:
					if msg.Name == "pause" {
						mpv.Query("pause")
					} else if msg.Name == "paused-for-cache" && !v {
						engine.OnBuffered()
					}
				case float64:
					if msg.Name == "time-pos" {
						engine.OnTimePos(v)
					} else if msg.Name == "duration" {
						engine.OnDuration(v)
					}
				}
			}
		}
	}
}

func ignoreCancel(err error) error {
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
