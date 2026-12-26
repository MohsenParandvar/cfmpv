// cfmpv sync server for Cloudflare Workers. server/main.go implements the same
// protocol for self-hosting; keep the two in step.
//
//   client -> server: {action: "init" | "pause" | "seek", time, paused, seq}
//   server -> client: welcome, pause, seek, ack (to the sender only), peers
//
// Sockets opened with ?role=remote (the web page) control playback but are not
// counted as viewers.
import page from "./index.html";

const MAX_SOCKETS = 64;
const MAX_MESSAGE_LENGTH = 512;
const MAX_TIME = 7 * 24 * 3600;
const EMPTY_ROOM_TTL_MS = 12 * 3600 * 1000;

const PAGE_HEADERS = {
  "content-type": "text/html; charset=utf-8",
  "content-security-policy":
    "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'",
  "referrer-policy": "no-referrer",
};

export default {
  async fetch(request, env) {
    const { pathname } = new URL(request.url);
    if (pathname === "/") return new Response(page, { headers: PAGE_HEADERS });
    if (pathname === "/health") return new Response("cfmpv");

    const match = pathname.match(/^\/room\/([a-zA-Z0-9_-]{1,64})$/);
    if (!match) return new Response("Not found", { status: 404 });
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected WebSocket upgrade", { status: 426 });
    }
    return env.ROOMS.get(env.ROOMS.idFromName(match[1])).fetch(request);
  },
};

// The playback position right now: a playing room keeps moving.
function positionAt(room, now) {
  return room.paused ? room.time : room.time + Math.max(0, now - room.updatedAt) / 1000;
}

function parseMessage(raw) {
  if (typeof raw !== "string" || raw.length > MAX_MESSAGE_LENGTH) return null;
  let m;
  try {
    m = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!m || !["init", "pause", "seek"].includes(m.action)) return null;
  if (!Number.isFinite(m.time) || m.time < 0 || m.time > MAX_TIME) return null;
  if (typeof m.paused !== "boolean" || !Number.isSafeInteger(m.seq)) return null;
  return m;
}

function send(ws, message) {
  try {
    ws.send(JSON.stringify(message));
  } catch {
    // The socket is already closing.
  }
}

export class RoomDO {
  constructor(state) {
    this.state = state;
    this.room = null; // {time, paused, updatedAt}; null until a viewer sets it
    state.blockConcurrencyWhile(async () => {
      this.room = (await state.storage.get("room")) ?? null;
    });
  }

  async fetch(request) {
    if (this.sockets().length >= MAX_SOCKETS) {
      return new Response("Room is full", { status: 429 });
    }
    const viewers = this.sockets("viewer");

    // Forget the position of a room that has been unused for a long time.
    if (viewers.length === 0 && this.room && Date.now() - this.room.updatedAt > EMPTY_ROOM_TTL_MS) {
      this.room = null;
      await this.state.storage.delete("room");
    }

    const role = new URL(request.url).searchParams.get("role") === "remote" ? "remote" : "viewer";
    const [client, server] = Object.values(new WebSocketPair());
    // Hibernation API: the object can sleep between events, which costs less.
    this.state.acceptWebSocket(server, [role]);
    this.sendWelcome(server);
    this.broadcastPeers();

    return new Response(null, { status: 101, webSocket: client });
  }

  async webSocketMessage(ws, raw) {
    const message = parseMessage(raw);
    if (!message) return;

    // Only the first viewer of an empty room may initialize it.
    if (message.action === "init" && this.room) {
      send(ws, { action: "ack", seq: message.seq });
      this.sendWelcome(ws);
      return;
    }

    this.room = { time: message.time, paused: message.paused, updatedAt: Date.now() };

    // The ack is queued in order with the broadcasts. A sender therefore knows
    // that anything received before the ack is older than its own update.
    send(ws, { action: "ack", seq: message.seq });
    const action = message.action === "init" ? "welcome" : message.action;
    for (const peer of this.sockets()) {
      if (peer !== ws) send(peer, { action, time: message.time, paused: message.paused });
    }

    // Persist so that the room survives hibernation and eviction.
    await this.state.storage.put("room", this.room);
  }

  async webSocketClose(ws, code) {
    // 1005, 1006 and 1015 are reserved and may not be sent in a close frame.
    this.close(ws, [1005, 1006, 1015].includes(code) ? 1000 : code);
    await this.leave(ws);
  }

  async webSocketError(ws) {
    this.close(ws, 1011);
    await this.leave(ws);
  }

  close(ws, code) {
    try {
      ws.close(code);
    } catch {
      // Already closed.
    }
  }

  // Open sockets, optionally only those with a role and without one leaving.
  sockets(role, leaving) {
    return this.state
      .getWebSockets(role)
      .filter((ws) => ws !== leaving && ws.readyState === WebSocket.READY_STATE_OPEN);
  }

  sendWelcome(ws) {
    if (!this.room) {
      send(ws, { action: "welcome", fresh: true, time: 0, paused: true });
      return;
    }
    send(ws, { action: "welcome", time: positionAt(this.room, Date.now()), paused: this.room.paused });
  }

  broadcastPeers(leaving) {
    const peers = this.sockets("viewer", leaving).length;
    for (const ws of this.sockets(undefined, leaving)) send(ws, { action: "peers", peers });
  }

  // When the last viewer leaves, freeze the position instead of letting it run.
  async leave(ws) {
    this.broadcastPeers(ws);
    if (this.sockets("viewer", ws).length > 0 || !this.room || this.room.paused) return;
    const now = Date.now();
    this.room = { time: positionAt(this.room, now), paused: true, updatedAt: now };
    for (const remote of this.sockets("remote", ws)) this.sendWelcome(remote);
    await this.state.storage.put("room", this.room);
  }
}
