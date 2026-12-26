package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRoomProtocol(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dial := func(query string) *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/room/r1"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	next := func(c *websocket.Conn, action string) map[string]any {
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				t.Fatal(action, err)
			}
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			if m["action"] == action {
				return m
			}
		}
	}
	write := func(c *websocket.Conn, s string) {
		if err := c.Write(ctx, websocket.MessageText, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}

	viewer := dial("")
	if next(viewer, "welcome")["fresh"] != true {
		t.Fatal("new room must be fresh")
	}
	remote := dial("?role=remote")
	if n := next(remote, "peers")["peers"]; n != float64(1) {
		t.Fatal("remote must not count as a viewer:", n)
	}
	write(viewer, `{"action":"seek","time":-1,"paused":false,"seq":1}`) // ignored
	write(viewer, `{"action":"init","time":5,"paused":false,"seq":2}`)
	if next(viewer, "ack")["seq"] != float64(2) {
		t.Fatal("invalid message was accepted")
	}
	if next(remote, "welcome")["time"] != float64(5) {
		t.Fatal("remote did not learn the initial state")
	}
	write(remote, `{"action":"pause","time":9,"paused":true,"seq":1}`)
	if next(viewer, "pause")["time"] != float64(9) {
		t.Fatal("viewer did not receive the pause")
	}

	for path, want := range map[string]string{"/": "<title>cfmpv</title>", "/health": "cfmpv"} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.Contains(string(body), want) {
			t.Fatal(path)
		}
	}
}
