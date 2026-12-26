package main

import (
	"testing"
	"time"
)

type fakePlayer struct {
	pauses  []bool
	seeks   []float64
	queries []string
}

func (f *fakePlayer) SetPause(p bool) { f.pauses = append(f.pauses, p) }
func (f *fakePlayer) Seek(s float64)  { f.seeks = append(f.seeks, s) }
func (f *fakePlayer) ShowText(string) {}
func (f *fakePlayer) Query(p string)  { f.queries = append(f.queries, p) }

type harness struct {
	*Engine
	player *fakePlayer
	sent   []SyncMessage
	clock  time.Time
}

func newHarness() *harness {
	h := &harness{player: &fakePlayer{}, clock: time.Unix(1000, 0)}
	h.Engine = NewEngine(h.player, func(m SyncMessage) { h.sent = append(h.sent, m) })
	h.now = func() time.Time { return h.clock }
	return h
}

func (h *harness) joined(paused bool, at float64) {
	h.OnRemote(SyncMessage{Action: actionWelcome, Paused: paused, Time: at})
	h.OnFileLoaded()
}

func TestNewViewerDoesNotResetRoom(t *testing.T) {
	h := newHarness()
	h.OnRemote(SyncMessage{Action: actionWelcome, Paused: false, Time: 300})
	// mpv reports its initial values while still loading.
	h.OnPauseValue(false)
	h.OnTimePos(0)
	h.clock = h.clock.Add(2 * time.Second)
	h.OnFileLoaded()
	if len(h.sent) != 0 {
		t.Fatalf("joining must not publish, sent %v", h.sent)
	}
	if len(h.player.seeks) != 1 || h.player.seeks[0] != 302 {
		t.Fatalf("want seek to 302, got %v", h.player.seeks)
	}
}

func TestFreshRoomIsInitializedAfterLoad(t *testing.T) {
	h := newHarness()
	h.OnRemote(SyncMessage{Action: actionWelcome, Fresh: true})
	if len(h.sent) != 0 {
		t.Fatal("must wait for the file")
	}
	h.OnFileLoaded()
	if len(h.sent) != 1 || h.sent[0].Action != actionInit {
		t.Fatalf("want init, got %v", h.sent)
	}
}

func TestRemoteChangesAreNotEchoed(t *testing.T) {
	h := newHarness()
	h.joined(false, 10)
	h.OnRemote(SyncMessage{Action: actionSeek, Time: 100})
	h.OnSeekPosition(100)
	h.OnRemote(SyncMessage{Action: actionPause, Paused: true, Time: 100})
	h.OnPauseValue(true)
	if len(h.sent) != 0 {
		t.Fatalf("echoed: %v", h.sent)
	}
}

func TestLocalPauseAndSeekArePublished(t *testing.T) {
	h := newHarness()
	h.joined(false, 0)
	h.OnTimePos(20)
	h.OnPauseValue(true)
	h.OnSeekPosition(80)
	if len(h.sent) != 2 || h.sent[0].Action != actionPause || h.sent[1].Action != actionSeek || h.sent[1].Time != 80 {
		t.Fatalf("got %v", h.sent)
	}
}

func TestOwnUpdateWinsUntilAcknowledged(t *testing.T) {
	h := newHarness()
	h.joined(true, 0)
	h.OnSeekPosition(50)
	h.OnRemote(SyncMessage{Action: actionSeek, Paused: true, Time: 90}) // older than ours
	if h.roomPos != 50 {
		t.Fatalf("stale message applied: %v", h.roomPos)
	}
	h.OnRemote(SyncMessage{Action: actionAck, Seq: 1})
	h.OnRemote(SyncMessage{Action: actionSeek, Paused: true, Time: 120})
	if h.roomPos != 120 {
		t.Fatalf("newer message ignored: %v", h.roomPos)
	}
}

func TestEndOfFileDoesNotPauseOthers(t *testing.T) {
	h := newHarness()
	h.joined(false, 0)
	h.OnDuration(100)
	h.OnTimePos(99.9)
	h.OnPauseValue(true)
	if len(h.sent) != 0 {
		t.Fatalf("got %v", h.sent)
	}
}

func TestRoomEndpoint(t *testing.T) {
	for input, want := range map[string]string{
		"https://x.workers.dev/":    "wss://x.workers.dev/room/a-1",
		"x.workers.dev":             "wss://x.workers.dev/room/a-1",
		"http://127.0.0.1:8787":     "ws://127.0.0.1:8787/room/a-1",
		"wss://x.workers.dev/base/": "wss://x.workers.dev/base/room/a-1",
	} {
		if got, err := roomEndpoint(input, "a-1"); err != nil || got != want {
			t.Errorf("%q: got %q, %v", input, got, err)
		}
	}
	for _, room := range []string{"", "a b", "../x", "a/b"} {
		if _, err := roomEndpoint("x.dev", room); err == nil {
			t.Errorf("room %q accepted", room)
		}
	}
}

func TestMediaValidationAndArgs(t *testing.T) {
	if validateMedia("https://example.com/a.mp4") != nil {
		t.Error("https link rejected")
	}
	for _, bad := range []string{"--script=evil.lua", "smb://host/file", "/no/such/file"} {
		if validateMedia(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	args := mpvArgs("x", "-name.mkv", nil)
	if args[len(args)-2] != "--" {
		t.Error("media must follow --")
	}
}

func TestSlowSeekIsNotEchoed(t *testing.T) {
	h := newHarness()
	h.joined(false, 10)
	h.OnRemote(SyncMessage{Action: actionSeek, Time: 100})
	h.clock = h.clock.Add(6 * time.Second) // the stream needed a while
	h.OnSeekPosition(100.1)
	if len(h.sent) != 0 {
		t.Fatalf("slow seek published: %v", h.sent)
	}
	h.OnSeekPosition(60) // the user really seeks
	if len(h.sent) != 1 {
		t.Fatalf("user seek lost: %v", h.sent)
	}
}

func TestCatchUpAfterBuffering(t *testing.T) {
	h := newHarness()
	h.joined(false, 0)
	h.clock = h.clock.Add(20 * time.Second)
	h.OnTimePos(12)
	h.OnBuffered()
	h.OnTimePos(12)
	h.OnBuffered() // cooling down
	if len(h.player.seeks) != 1 || h.player.seeks[0] != 20 || len(h.sent) != 0 {
		t.Fatalf("seeks %v, sent %v", h.player.seeks, h.sent)
	}
}

func TestInviteLink(t *testing.T) {
	link, err := inviteLink("wss://x.workers.dev/", "a-1")
	if err != nil || link != "https://x.workers.dev/#a-1" {
		t.Fatal(link, err)
	}
	server, room, ok := parseInvite(" " + link + " ")
	if !ok || server != "https://x.workers.dev" || room != "a-1" {
		t.Fatal(server, room, ok)
	}
	if _, _, ok := parseInvite("/tmp/a#b"); ok {
		t.Fatal("not an invite")
	}
}
