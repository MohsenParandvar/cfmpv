// Command server is the self-hosted alternative to the Cloudflare Worker. It
// speaks the same protocol as worker/src/index.js and serves the same web page.
// Rooms are kept in memory.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"

	"cfmpv/worker"
)

const (
	maxSockets  = 64
	maxRooms    = 10000
	maxMessage  = 512
	maxTime     = 7 * 24 * 3600
	emptyTTL    = 12 * time.Hour
	pingEvery   = 20 * time.Second
	ioTimeout   = 5 * time.Second
	pageCSP     = "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'"
	contentType = "text/html; charset=utf-8"
)

var roomPath = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type message struct {
	Action string   `json:"action"`
	Time   *float64 `json:"time,omitempty"`
	Paused *bool    `json:"paused,omitempty"`
	Seq    *int64   `json:"seq,omitempty"`
	Fresh  bool     `json:"fresh,omitempty"`
	Peers  *int     `json:"peers,omitempty"`
}

type socket struct {
	remote bool
	out    chan message
	close  context.CancelFunc
}

// send never blocks; a socket that cannot keep up is dropped and reconnects.
func (s *socket) send(m message) {
	select {
	case s.out <- m:
	default:
		s.close()
	}
}

type room struct {
	sockets   []*socket
	set       bool
	time      float64
	paused    bool
	updatedAt time.Time
}

func (r *room) position(now time.Time) float64 {
	if r.paused {
		return r.time
	}
	return r.time + now.Sub(r.updatedAt).Seconds()
}

func (r *room) viewers() (n int) {
	for _, s := range r.sockets {
		if !s.remote {
			n++
		}
	}
	return
}

func (r *room) welcome(s *socket) {
	at, paused := 0.0, true
	if r.set {
		at, paused = r.position(time.Now()), r.paused
	}
	s.send(message{Action: "welcome", Fresh: !r.set, Time: &at, Paused: &paused})
}

func (r *room) broadcastPeers() {
	n := r.viewers()
	for _, s := range r.sockets {
		s.send(message{Action: "peers", Peers: &n})
	}
}

// hub owns every room; one lock is plenty for this amount of traffic.
type hub struct {
	mu    sync.Mutex
	rooms map[string]*room
}

func (h *hub) join(name string, s *socket) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	r := h.rooms[name]
	if r == nil {
		if len(h.rooms) >= maxRooms {
			for n, old := range h.rooms {
				if len(old.sockets) == 0 {
					delete(h.rooms, n)
				}
			}
		}
		if len(h.rooms) >= maxRooms {
			return false
		}
		r = &room{}
		h.rooms[name] = r
	}
	if len(r.sockets) >= maxSockets {
		return false
	}
	if r.viewers() == 0 && r.set && now.Sub(r.updatedAt) > emptyTTL {
		r.set = false
	}
	r.sockets = append(r.sockets, s)
	r.welcome(s)
	r.broadcastPeers()
	return true
}

func (h *hub) leave(name string, s *socket) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rooms[name]
	if r == nil {
		return
	}
	r.sockets = slices.DeleteFunc(r.sockets, func(other *socket) bool { return other == s })
	r.broadcastPeers()
	// When the last viewer leaves, freeze the position.
	if r.viewers() == 0 && r.set && !r.paused {
		now := time.Now()
		r.time, r.paused, r.updatedAt = r.position(now), true, now
		for _, remote := range r.sockets {
			r.welcome(remote)
		}
	}
	if len(r.sockets) == 0 && !r.set {
		delete(h.rooms, name)
	}
}

func valid(m message) bool {
	return (m.Action == "init" || m.Action == "pause" || m.Action == "seek") &&
		m.Time != nil && m.Paused != nil && m.Seq != nil &&
		*m.Time >= 0 && *m.Time <= maxTime && !math.IsNaN(*m.Time)
}

func (h *hub) update(name string, from *socket, m message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rooms[name]
	if r == nil {
		return
	}
	// The ack is queued before anything newer, see the Worker.
	from.send(message{Action: "ack", Seq: m.Seq})
	if m.Action == "init" {
		if r.set {
			r.welcome(from)
			return
		}
		m.Action = "welcome"
	}
	r.set, r.time, r.paused, r.updatedAt = true, *m.Time, *m.Paused, time.Now()
	for _, s := range r.sockets {
		if s != from {
			s.send(message{Action: m.Action, Time: m.Time, Paused: m.Paused})
		}
	}
}

func (h *hub) serveRoom(w http.ResponseWriter, req *http.Request) {
	name := req.PathValue("room")
	if !roomPath.MatchString(name) {
		http.NotFound(w, req)
		return
	}
	// No cookies or credentials exist, so any origin may connect, as on the Worker.
	conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxMessage)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &socket{remote: req.URL.Query().Get("role") == "remote", out: make(chan message, 32), close: cancel}
	if !h.join(name, s) {
		_ = conn.Close(websocket.StatusTryAgainLater, "room is full")
		return
	}
	defer h.leave(name, s)

	go func() {
		defer cancel()
		ping := time.NewTicker(pingEvery)
		defer ping.Stop()
		for {
			var err error
			select {
			case <-ctx.Done():
				return
			case m := <-s.out:
				raw, _ := json.Marshal(m)
				wctx, done := context.WithTimeout(ctx, ioTimeout)
				err = conn.Write(wctx, websocket.MessageText, raw)
				done()
			case <-ping.C:
				pctx, done := context.WithTimeout(ctx, ioTimeout)
				err = conn.Ping(pctx)
				done()
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(raw, &m) == nil && valid(m) {
			h.update(name, s, m)
		}
	}
}

func newHandler() http.Handler {
	h := &hub{rooms: map[string]*room{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Security-Policy", pageCSP)
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(worker.Page)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("cfmpv"))
	})
	mux.HandleFunc("GET /room/{room}", h.serveRoom)
	return mux
}

func main() {
	addr := flag.String("addr", ":8787", "address to listen on")
	cert := flag.String("tls-cert", "", "TLS certificate file (optional)")
	key := flag.String("tls-key", "", "TLS key file (optional)")
	flag.Parse()

	srv := &http.Server{Addr: *addr, Handler: newHandler(), ReadHeaderTimeout: ioTimeout}
	log.Printf("cfmpv server listening on %s", *addr)
	if *cert != "" {
		log.Fatal(srv.ListenAndServeTLS(*cert, *key))
	}
	log.Fatal(srv.ListenAndServe())
}
