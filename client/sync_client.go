package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type SyncMessage struct {
	Action string  `json:"action"` // "pause" | "seek" | "state"
	Time   float64 `json:"time"`
	Paused bool    `json:"paused"`
	TS     int64   `json:"ts"`
}

type SyncClient struct {
	conn          *websocket.Conn
	cancel        context.CancelFunc
	mu            sync.Mutex
	suppressUntil time.Time
	onRemote      func(SyncMessage)
	onStatus      func(string)
}

func NewSyncClient(onRemote func(SyncMessage), onStatus func(string)) *SyncClient {
	return &SyncClient{onRemote: onRemote, onStatus: onStatus}
}

func (s *SyncClient) Connect(workerURL, room string) error {
	base := strings.TrimRight(workerURL, "/")
	if strings.HasPrefix(base, "https://") {
		base = "wss://" + strings.TrimPrefix(base, "https://")
	} else if strings.HasPrefix(base, "http://") {
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	endpoint := fmt.Sprintf("%s/room/%s", base, room)

	ctx, cancel := context.WithCancel(context.Background())
	conn, _, err := websocket.Dial(ctx, endpoint, nil)
	if err != nil {
		cancel()
		return err
	}

	s.mu.Lock()
	s.conn = conn
	s.cancel = cancel
	s.mu.Unlock()

	if s.onStatus != nil {
		s.onStatus("متصل شد (Synced)")
	}
	go s.readLoop(ctx, conn)
	return nil
}

func (s *SyncClient) SuppressLocalFor(d time.Duration) {
	s.mu.Lock()
	s.suppressUntil = time.Now().Add(d)
	s.mu.Unlock()
}

func (s *SyncClient) IsSuppressed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.suppressUntil)
}

func (s *SyncClient) Send(msg SyncMessage) {
	if s.IsSuppressed() {
		return
	}
	msg.TS = time.Now().UnixMilli()
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}

	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = conn.Write(ctx, websocket.MessageText, raw)
}

func (s *SyncClient) readLoop(ctx context.Context, conn *websocket.Conn) {
	defer func() {
		if s.onStatus != nil {
			s.onStatus("قطع شد")
		}
	}()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg SyncMessage
		if err := json.Unmarshal(data, &msg); err == nil && s.onRemote != nil {
			s.onRemote(msg)
		}
	}
}

func (s *SyncClient) Close() {
	s.mu.Lock()
	cancel := s.cancel
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "bye")
	}
}