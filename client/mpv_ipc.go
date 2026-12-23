package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

type MPVEvent struct {
	Event string  `json:"event"`
	Name  string  `json:"name"`
	Data  any     `json:"data"`
}

type MPVController struct {
	binPath string
	ipcAddr string
	cmd     *exec.Cmd
	conn    net.Conn
	mu      sync.Mutex
	reqID   int
	onEvent func(MPVEvent)
	done    chan struct{}
}

func NewMPVController(binPath, ipcAddr string, onEvent func(MPVEvent)) *MPVController {
	return &MPVController{
		binPath: binPath,
		ipcAddr: ipcAddr,
		onEvent: onEvent,
		done:    make(chan struct{}),
	}
}

func (m *MPVController) Start(media string) error {
	if runtime.GOOS != "windows" {
		_ = os.Remove(m.ipcAddr)
	}

	m.cmd = buildMPVCmd(m.binPath, m.ipcAddr, media)
	if err := m.cmd.Start(); err != nil {
		return err
	}

	var conn net.Conn
	var err error
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err = dialMPV(m.ipcAddr)
		if err == nil {
			break
		}
		time.Sleep(120 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("اتصال به IPC پلیر ممکن نشد: %w", err)
	}

	m.mu.Lock()
	m.conn = conn
	m.mu.Unlock()

	go m.readLoop(conn)

	// ثبت propertyهای مورد نیاز برای سینک
	_ = m.SendCommand([]any{"observe_property", 1, "pause"})
	_ = m.SendCommand([]any{"observe_property", 2, "time-pos"})
	return nil
}

func (m *MPVController) SendCommand(cmd []any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn == nil {
		return nil
	}
	m.reqID++
	payload := map[string]any{
		"command":    cmd,
		"request_id": m.reqID,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = m.conn.Write(b)
	return err
}

func (m *MPVController) SetPause(paused bool) error {
	return m.SendCommand([]any{"set_property", "pause", paused})
}

func (m *MPVController) Seek(seconds float64) error {
	return m.SendCommand([]any{"set_property", "time-pos", seconds})
}

func (m *MPVController) readLoop(conn net.Conn) {
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		select {
		case <-m.done:
			return
		default:
		}
		var ev MPVEvent
		if err := json.Unmarshal(scanner.Bytes(), &ev); err == nil && ev.Event != "" {
			if m.onEvent != nil {
				m.onEvent(ev)
			}
		}
	}
}

func (m *MPVController) Stop() {
	select {
	case <-m.done:
	default:
		close(m.done)
	}
	m.mu.Lock()
	if m.conn != nil {
		_ = m.conn.Close()
		m.conn = nil
	}
	m.mu.Unlock()
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
		_, _ = m.cmd.Process.Wait()
	}
	if runtime.GOOS != "windows" {
		_ = os.Remove(m.ipcAddr)
	}
}