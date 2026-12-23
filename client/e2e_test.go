//go:build !windows

package main

// End-to-end test with real mpv processes and a running Worker:
//
//	cd worker && npm run dev
//	CFMPV_E2E_WORKER=http://127.0.0.1:8787 CFMPV_E2E_MEDIA=/path/video.mp4 go test -v -run E2E

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// cutter is a TCP relay whose connections can be dropped to simulate an outage.
type cutter struct {
	net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func newCutter(t *testing.T, target string) *cutter {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &cutter{Listener: l}
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			c.mu.Lock()
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			go io.Copy(in, out)
			go io.Copy(out, in)
		}
	}()
	return c
}

func (c *cutter) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.conns {
		conn.Close()
	}
	c.conns = nil
}

type viewer struct {
	t       *testing.T
	name    string
	conn    net.Conn
	r       *bufio.Reader
	session *Session
	done    chan error
}

func join(t *testing.T, ctx context.Context, name, worker, room string) *viewer {
	media := os.Getenv("CFMPV_E2E_MEDIA")
	s := NewSession(Config{WorkerURL: worker, Room: room, Media: media,
		MPVArgs: []string{"--vo=null", "--ao=null", "--no-config"}},
		func(st string) { t.Log(name, st) })
	addr := make(chan string, 1)
	s.onIPC = func(a string) { addr <- a }
	v := &viewer{t: t, name: name, session: s, done: make(chan error, 1)}
	go func() { v.done <- s.Run(ctx) }()
	select {
	case a := <-addr:
		conn, err := dialMPV(a)
		if err != nil {
			t.Fatal(err)
		}
		v.conn, v.r = conn, bufio.NewReader(conn)
	case err := <-v.done:
		t.Fatal(name, "did not start:", err)
	}
	return v
}

func (v *viewer) run(args ...any) any {
	b, _ := json.Marshal(map[string]any{"command": args, "request_id": 7})
	if _, err := v.conn.Write(append(b, '\n')); err != nil {
		v.t.Fatal(err)
	}
	for {
		line, err := v.r.ReadBytes('\n')
		if err != nil {
			v.t.Fatal(err)
		}
		var m MPVMessage
		if json.Unmarshal(line, &m) == nil && m.RequestID == 7 {
			return m.Data
		}
	}
}

func (v *viewer) state() (paused bool, pos float64) {
	paused, _ = v.run("get_property", "pause").(bool)
	pos, _ = v.run("get_property", "time-pos").(float64)
	return
}

// expect waits until the viewer matches, then checks that it stays that way.
func (v *viewer) expect(step string, paused bool, pos float64) {
	v.t.Helper()
	started := time.Now()
	ok := func() (bool, bool, float64, float64) {
		p, at := v.state()
		want := pos
		if !paused {
			want += time.Since(started).Seconds()
		}
		return p == paused && math.Abs(at-want) < 2, p, at, want
	}
	for {
		good, p, at, want := ok()
		if good {
			break
		}
		if time.Since(started) > 6*time.Second {
			v.t.Fatalf("%s: %s is paused=%v at %.1f, want paused=%v at %.1f", step, v.name, p, at, paused, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(1200 * time.Millisecond)
	if good, p, at, want := ok(); !good {
		v.t.Fatalf("%s: %s drifted to paused=%v at %.1f, want paused=%v at %.1f", step, v.name, p, at, paused, want)
	}
	v.t.Log("ok:", v.name, step)
}

func TestE2E(t *testing.T) {
	worker := os.Getenv("CFMPV_E2E_WORKER")
	if worker == "" {
		t.Skip("set CFMPV_E2E_WORKER and CFMPV_E2E_MEDIA to run")
	}
	u, err := url.Parse(worker)
	if err != nil {
		t.Fatal(err)
	}
	relay := newCutter(t, u.Host)
	defer relay.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	room := "e2e-" + strconv.FormatInt(time.Now().UnixNano(), 36)

	a := join(t, ctx, "A", worker, room)
	a.expect("starts fresh room", false, 0)
	a.run("seek", 100, "absolute+exact")
	a.expect("after own seek", false, 100)

	_, apos := a.state()
	b := join(t, ctx, "B", "http://"+relay.Addr().String(), room)
	_, now := a.state()
	b.expect("late joiner catches up", false, now)
	_, now = a.state()
	if now < apos {
		t.Fatalf("joining rewound the first viewer: %.1f -> %.1f", apos, now)
	}

	a.run("set_property", "pause", true)
	_, at := a.state()
	b.expect("follows pause", true, at)
	b.run("seek", 200, "absolute+exact")
	a.expect("follows seek while paused", true, 200)
	b.run("set_property", "pause", false)
	a.expect("follows resume", false, 200)

	for i := range 8 {
		a.run("seek", 30+i*5, "absolute+exact")
		b.run("seek", 150+i*5, "absolute+exact")
	}
	time.Sleep(3 * time.Second)
	_, ap := a.state()
	_, bp := b.state()
	if math.Abs(ap-bp) > 2 {
		t.Fatalf("diverged after simultaneous seeks: A %.1f, B %.1f", ap, bp)
	}
	t.Logf("ok: converged after simultaneous seeks: A %.1f, B %.1f", ap, bp)

	relay.cut()
	a.run("seek", 250, "absolute+exact")
	_, now = a.state()
	b.expect("reconnects and resyncs", false, now)

	a.run("quit")
	select {
	case err := <-a.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("closing mpv did not end the session")
	}
	t.Log("ok: closing mpv ends the session")
	cancel()
	<-b.done
}
