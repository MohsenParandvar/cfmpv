package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"time"
)

// request_id values of the property queries; their replies are matched on these.
const (
	queryPauseID  = 101
	queryPosID    = 102
	queryLoadedID = 103
)

const (
	ipcStartTimeout = 10 * time.Second
	ipcWriteTimeout = 2 * time.Second
	quitGrace       = 2 * time.Second
)

// MPVMessage is an event or a command reply read from mpv's JSON IPC.
type MPVMessage struct {
	Event     string `json:"event"`
	Name      string `json:"name"`
	Data      any    `json:"data"`
	Reason    string `json:"reason"`
	RequestID int    `json:"request_id"`
	Error     string `json:"error"`
}

// MPVController owns one mpv process and its IPC connection.
type MPVController struct {
	cmd      *exec.Cmd
	ipcAddr  string
	conn     net.Conn
	messages chan MPVMessage
	exited   chan struct{} // closed when the process has ended
	stopped  chan struct{} // closed by Stop
	cleanup  func()
}

// StartMPV launches mpv and connects to its IPC server.
func StartMPV(ctx context.Context, binPath, media string, extraArgs ...string) (*MPVController, error) {
	ipcAddr, cleanup, err := newIPCAddress()
	if err != nil {
		return nil, err
	}

	cmd := buildMPVCmd(binPath, ipcAddr, media, extraArgs)
	if err := cmd.Start(); err != nil {
		cleanup()
		return nil, fmt.Errorf("could not start mpv: %w", err)
	}

	m := &MPVController{
		cmd:      cmd,
		ipcAddr:  ipcAddr,
		messages: make(chan MPVMessage, 256),
		exited:   make(chan struct{}),
		stopped:  make(chan struct{}),
		cleanup:  cleanup,
	}
	go func() {
		_ = cmd.Wait()
		close(m.exited)
	}()

	deadline := time.After(ipcStartTimeout)
	for {
		if m.conn, err = dialMPV(ipcAddr); err == nil {
			break
		}
		select {
		case <-m.exited:
			cleanup()
			return nil, fmt.Errorf("mpv exited during startup; check the mpv path")
		case <-ctx.Done():
			m.Stop()
			return nil, ctx.Err()
		case <-deadline:
			m.Stop()
			return nil, fmt.Errorf("could not connect to the mpv IPC server: %w", err)
		case <-time.After(100 * time.Millisecond):
		}
	}

	go m.readLoop()

	for i, property := range []string{"pause", "time-pos", "duration", "paused-for-cache"} {
		m.command("observe_property", i+1, property)
	}
	// The file may have loaded before we connected, so ask for its state too.
	m.send(queryLoadedID, "get_property", "seekable")
	return m, nil
}

// send writes one command. A broken pipe means mpv is exiting, which is
// reported through Exited, so write errors are not returned.
func (m *MPVController) send(requestID int, args ...any) {
	b, err := json.Marshal(map[string]any{"command": args, "request_id": requestID})
	if err != nil || m.conn == nil {
		return
	}
	_ = m.conn.SetWriteDeadline(time.Now().Add(ipcWriteTimeout))
	_, _ = m.conn.Write(append(b, '\n'))
}

func (m *MPVController) command(args ...any) { m.send(0, args...) }

func (m *MPVController) SetPause(paused bool) { m.command("set_property", "pause", paused) }

func (m *MPVController) Seek(seconds float64) { m.command("seek", seconds, "absolute+exact") }

func (m *MPVController) ShowText(text string) { m.command("show-text", text, 2500) }

func (m *MPVController) Query(property string) {
	id := queryPosID
	if property == "pause" {
		id = queryPauseID
	}
	m.send(id, "get_property", property)
}

func (m *MPVController) Messages() <-chan MPVMessage { return m.messages }

func (m *MPVController) Exited() <-chan struct{} { return m.exited }

func (m *MPVController) readLoop() {
	scanner := bufio.NewScanner(m.conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var msg MPVMessage
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			continue
		}
		select {
		case m.messages <- msg:
		case <-m.stopped:
			return
		}
	}
}

// Stop asks mpv to quit and kills it if it does not. It must be called once.
func (m *MPVController) Stop() {
	close(m.stopped)
	m.command("quit")
	select {
	case <-m.exited:
	case <-time.After(quitGrace):
		_ = m.cmd.Process.Kill()
		<-m.exited
	}
	if m.conn != nil {
		_ = m.conn.Close()
	}
	m.cleanup()
}
