package main

import (
	"fmt"
	"math"
	"time"
)

// Protocol actions. The Worker in worker/src/index.ts speaks the same protocol.
const (
	actionWelcome = "welcome" // server: room snapshot (on join, or when "init" is rejected)
	actionInit    = "init"    // client: first state of an empty room
	actionPause   = "pause"   // both: pause or resume
	actionSeek    = "seek"    // both: jump to a position
	actionAck     = "ack"     // server: our own update was applied
	actionPeers   = "peers"   // server: number of connected viewers changed
)

// SyncMessage is the JSON document exchanged with the Worker.
type SyncMessage struct {
	Action string  `json:"action"`
	Time   float64 `json:"time"`
	Paused bool    `json:"paused"`
	Seq    int64   `json:"seq,omitempty"`
	Fresh  bool    `json:"fresh,omitempty"`
	Peers  int     `json:"peers,omitempty"`
}

const (
	// Differences smaller than these are network jitter, not a user action.
	playingTolerance = 1.5
	pausedTolerance  = 0.5

	// After buffering, jump only when this far behind, and not too often.
	bufferedTolerance = 3.0
	bufferedCooldown  = 30 * time.Second
)

// Player is what the engine needs from mpv.
type Player interface {
	SetPause(paused bool)
	Seek(seconds float64)
	ShowText(text string)
	// Query asks for the current value of a property; the answer is delivered
	// to OnPauseValue or OnSeekPosition.
	Query(property string)
}

// Engine decides what to send to the room and what to apply to the player.
// It is not safe for concurrent use: the session loop owns it.
//
// Echoes are detected by comparing the player with the room state instead of
// ignoring events for a fixed time, so slow machines cannot cause feedback loops.
type Engine struct {
	player Player
	send   func(SyncMessage)
	now    func() time.Time

	roomKnown  bool
	roomPaused bool
	roomPos    float64
	roomAt     time.Time

	needInit bool
	loaded   bool
	paused   bool
	pos      float64
	duration float64

	// Target of our last seek, while mpv may still report having reached it.
	ownSeek    float64
	hasOwnSeek bool
	lastCatch  time.Time

	seq     int64
	pending int // updates sent but not yet acknowledged
}

func NewEngine(player Player, send func(SyncMessage)) *Engine {
	return &Engine{player: player, send: send, now: time.Now}
}

// expected returns where the room is right now.
func (e *Engine) expected() float64 {
	p := e.roomPos
	if !e.roomPaused {
		p += e.now().Sub(e.roomAt).Seconds()
	}
	if e.duration > 0 && p > e.duration {
		p = e.duration
	}
	return p
}

func (e *Engine) setRoom(paused bool, pos float64) {
	e.roomKnown, e.roomPaused, e.roomPos, e.roomAt = true, paused, pos, e.now()
}

func (e *Engine) publish(action string, paused bool, pos float64) {
	e.seq++
	e.pending++
	e.send(SyncMessage{Action: action, Paused: paused, Time: pos, Seq: e.seq})
}

// apply makes the player match the room.
func (e *Engine) apply() {
	if !e.loaded || !e.roomKnown {
		return
	}
	target := e.expected()
	tolerance := 1.0
	if e.roomPaused {
		tolerance = 0.2
	}
	if math.Abs(e.pos-target) > tolerance {
		e.player.Seek(target)
		e.pos, e.ownSeek, e.hasOwnSeek = target, target, true
	}
	// Always sent: the cached pause flag may be stale and the command is idempotent.
	e.player.SetPause(e.roomPaused)
	e.paused = e.roomPaused
}

// Disconnected forgets the room; the next welcome message restores it.
func (e *Engine) Disconnected() {
	e.roomKnown, e.needInit, e.pending = false, false, 0
}

// OnRemote handles a message from the Worker.
func (e *Engine) OnRemote(m SyncMessage) {
	switch m.Action {
	case actionAck:
		if e.pending > 0 {
			e.pending--
		}
	case actionWelcome:
		if m.Fresh {
			e.roomKnown, e.needInit = false, true
			e.initRoom()
			return
		}
		e.needInit = false
		e.setRoom(m.Paused, m.Time)
		e.apply()
	case actionPause, actionSeek:
		// The server handled this before our unacknowledged update, so ours wins.
		if e.pending > 0 {
			return
		}
		e.needInit = false
		e.setRoom(m.Paused, m.Time)
		e.apply()
		if e.loaded {
			e.player.ShowText(describe(m))
		}
	}
}

func (e *Engine) initRoom() {
	if !e.needInit || !e.loaded {
		return
	}
	e.needInit = false
	e.setRoom(e.paused, e.pos)
	e.publish(actionInit, e.paused, e.pos)
}

// OnStartFile is called when mpv begins opening a file.
func (e *Engine) OnStartFile() { e.loaded, e.pos, e.duration, e.hasOwnSeek = false, 0, 0, false }

// OnFileLoaded is called once mpv can seek in the file.
func (e *Engine) OnFileLoaded() {
	e.loaded = true
	if e.needInit {
		e.initRoom()
		return
	}
	e.apply()
}

func (e *Engine) OnTimePos(t float64) {
	e.pos = t
	// Playback has moved on, so a later seek near the target is the user's.
	if e.hasOwnSeek && t > e.ownSeek+3 {
		e.hasOwnSeek = false
	}
}
func (e *Engine) OnDuration(d float64) { e.duration = d }

// OnPauseValue receives the current pause flag after a pause change. It is read
// back from mpv so that it already reflects every command we sent before.
func (e *Engine) OnPauseValue(paused bool) {
	e.paused = paused
	if !e.loaded || !e.roomKnown || paused == e.roomPaused {
		return
	}
	// mpv pauses by itself at the end of the file; do not stop the others for that.
	if paused && e.duration > 0 && e.pos >= e.duration-0.5 {
		return
	}
	e.setRoom(paused, e.pos)
	e.publish(actionPause, paused, e.pos)
}

// OnSeekPosition receives the position after mpv finished a seek.
func (e *Engine) OnSeekPosition(t float64) {
	e.pos = t
	if !e.loaded || !e.roomKnown {
		return
	}
	tolerance := playingTolerance
	if e.roomPaused {
		tolerance = pausedTolerance
	}
	if math.Abs(t-e.expected()) <= tolerance {
		return // our own remote-controlled seek
	}
	// On a slow stream our seek can finish after the room has moved on.
	if e.hasOwnSeek && t > e.ownSeek-1 && t < e.ownSeek+2 {
		return
	}
	e.hasOwnSeek = false
	e.setRoom(e.roomPaused, t)
	e.publish(actionSeek, e.roomPaused, t)
}

// OnBuffered catches up after mpv waited for data.
func (e *Engine) OnBuffered() {
	if !e.loaded || !e.roomKnown || e.roomPaused || e.expected()-e.pos < bufferedTolerance ||
		e.now().Sub(e.lastCatch) < bufferedCooldown {
		return
	}
	e.lastCatch = e.now()
	e.apply()
}

// Resync jumps back to the room position, e.g. after buffering.
func (e *Engine) Resync() { e.apply() }

func describe(m SyncMessage) string {
	s := int(m.Time)
	at := fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	switch {
	case m.Action == actionSeek:
		return "A viewer jumped to " + at
	case m.Paused:
		return "A viewer paused at " + at
	default:
		return "A viewer resumed playback"
	}
}
