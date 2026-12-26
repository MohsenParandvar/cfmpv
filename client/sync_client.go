package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	dialTimeout  = 10 * time.Second
	writeTimeout = 3 * time.Second
	pingEvery    = 10 * time.Second
	pingTimeout  = 5 * time.Second
	firstRetry   = 300 * time.Millisecond
	maxBackoff   = 15 * time.Second
)

// Must match the route regexp of the Worker.
var roomPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// roomEndpoint turns user input into the WebSocket URL of a room.
func roomEndpoint(workerURL, room string) (string, error) {
	if !roomPattern.MatchString(room) {
		return "", errors.New("the room code may only contain letters, digits, '-' and '_' (max 64)")
	}
	raw := strings.TrimSpace(workerURL)
	if !strings.Contains(raw, "://") {
		raw = "wss://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid Worker URL: %q", workerURL)
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("unsupported Worker URL scheme: %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/room/" + room
	u.RawPath, u.RawQuery, u.Fragment = "", "", ""
	return u.String(), nil
}

// syncEvent is either a connection change or a message from the Worker.
type syncEvent struct {
	connected    bool
	disconnected bool
	msg          *SyncMessage
}

// SyncClient keeps one room connection alive and reconnects when it drops.
type SyncClient struct {
	events chan syncEvent
	out    chan SyncMessage
}

// DialRoom connects once (so configuration errors are reported immediately)
// and then maintains the connection until ctx is cancelled.
func DialRoom(ctx context.Context, endpoint string) (*SyncClient, error) {
	conn, err := dial(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("could not connect to the Worker: %w", err)
	}
	s := &SyncClient{events: make(chan syncEvent, 64), out: make(chan SyncMessage, 64)}
	go s.run(ctx, endpoint, conn)
	return s, nil
}

func dial(ctx context.Context, endpoint string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, endpoint, nil)
	return conn, err
}

// Send queues a message without blocking the caller.
func (s *SyncClient) Send(msg SyncMessage) {
	select {
	case s.out <- msg:
	default: // the connection is stuck; a reconnect will resynchronize
	}
}

func (s *SyncClient) emit(ctx context.Context, ev syncEvent) {
	select {
	case s.events <- ev:
	case <-ctx.Done():
	}
}

func (s *SyncClient) run(ctx context.Context, endpoint string, conn *websocket.Conn) {
	backoff := firstRetry
	for {
		if conn != nil {
			// Drop updates from before this connection; they are stale.
			for len(s.out) > 0 {
				<-s.out
			}
			s.emit(ctx, syncEvent{connected: true})
			s.serve(ctx, conn)
			if ctx.Err() != nil {
				return
			}
			s.emit(ctx, syncEvent{disconnected: true})
			backoff = firstRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		var err error
		if conn, err = dial(ctx, endpoint); err != nil {
			conn = nil
			backoff = min(backoff*2, maxBackoff)
		}
	}
}

// serve pumps one connection until it fails or ctx is cancelled.
func (s *SyncClient) serve(ctx context.Context, conn *websocket.Conn) {
	connCtx, cancel := context.WithCancel(context.Background())
	readDone := make(chan struct{})
	defer func() {
		cancel()
		_ = conn.CloseNow()
		<-readDone
	}()

	go func() {
		defer close(readDone)
		for {
			_, data, err := conn.Read(connCtx)
			if err != nil {
				return
			}
			var msg SyncMessage
			if json.Unmarshal(data, &msg) == nil {
				s.emit(ctx, syncEvent{msg: &msg})
			}
		}
	}()

	// Pings run beside the writer so a slow pong never delays an update.
	go func() {
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-t.C:
				pctx, pcancel := context.WithTimeout(connCtx, pingTimeout)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					_ = conn.CloseNow() // makes Read fail, which triggers a reconnect
					return
				}
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "bye")
			return
		case <-readDone:
			return
		case msg := <-s.out:
			raw, err := json.Marshal(msg)
			if err != nil {
				continue
			}
			wctx, wcancel := context.WithTimeout(connCtx, writeTimeout)
			err = conn.Write(wctx, websocket.MessageText, raw)
			wcancel()
			if err != nil {
				return
			}
		}
	}
}
