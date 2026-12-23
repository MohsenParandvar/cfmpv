export interface Env {
  ROOMS: DurableObjectNamespace;
}

// Protocol (keep in sync with client/engine.go):
//   client -> server: {action: "init" | "pause" | "seek", time, paused, seq}
//   server -> client: welcome, pause, seek, ack (to the sender only), peers
interface ClientMessage {
  action: "init" | "pause" | "seek";
  time: number;
  paused: boolean;
  seq: number;
}

interface RoomState {
  time: number; // playback position in seconds at `updatedAt`
  paused: boolean;
  updatedAt: number; // server clock, ms
}

const MAX_PEERS = 32;
const MAX_MESSAGE_LENGTH = 512;
const MAX_TIME = 7 * 24 * 3600;
const EMPTY_ROOM_TTL_MS = 12 * 3600 * 1000;

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const url = new URL(request.url);
    const match = url.pathname.match(/^\/room\/([a-zA-Z0-9_-]{1,64})$/);
    if (!match) {
      return new Response("Use /room/<room-id> with WebSocket", { status: 404 });
    }
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected WebSocket upgrade", { status: 426 });
    }

    const id = env.ROOMS.idFromName(match[1]!);
    return env.ROOMS.get(id).fetch(request);
  },
};

// The playback position right now: a playing room keeps moving.
function positionAt(state: RoomState, now: number): number {
  return state.paused ? state.time : state.time + Math.max(0, now - state.updatedAt) / 1000;
}

function parseMessage(raw: string): ClientMessage | null {
  if (raw.length > MAX_MESSAGE_LENGTH) return null;
  let m: Partial<ClientMessage> | null;
  try {
    m = JSON.parse(raw) as Partial<ClientMessage> | null;
  } catch {
    return null;
  }
  if (!m || (m.action !== "init" && m.action !== "pause" && m.action !== "seek")) return null;
  if (typeof m.time !== "number" || !Number.isFinite(m.time) || m.time < 0 || m.time > MAX_TIME) return null;
  if (typeof m.paused !== "boolean") return null;
  if (!Number.isSafeInteger(m.seq)) return null;
  return m as ClientMessage;
}

function send(ws: WebSocket, message: object): void {
  try {
    ws.send(JSON.stringify(message));
  } catch {
    // The socket is already closing.
  }
}

export class RoomDO {
  private state: DurableObjectState;
  private room: RoomState | null = null; // null until a viewer initializes it

  constructor(state: DurableObjectState) {
    this.state = state;
    this.state.blockConcurrencyWhile(async () => {
      this.room = (await this.state.storage.get<RoomState>("room")) ?? null;
    });
  }

  async fetch(_request: Request): Promise<Response> {
    const others = this.peers();
    if (others.length >= MAX_PEERS) {
      return new Response("Room is full", { status: 429 });
    }

    // Forget the position of a room that has been unused for a long time.
    if (others.length === 0 && this.room && Date.now() - this.room.updatedAt > EMPTY_ROOM_TTL_MS) {
      this.room = null;
      await this.state.storage.delete("room");
    }

    const pair = new WebSocketPair();
    const [client, server] = Object.values(pair) as [WebSocket, WebSocket];

    // Hibernation API: the object can sleep between events, which costs less.
    this.state.acceptWebSocket(server);
    this.sendWelcome(server);
    this.broadcastPeers(this.peers());

    return new Response(null, { status: 101, webSocket: client });
  }

  async webSocketMessage(ws: WebSocket, raw: string | ArrayBuffer): Promise<void> {
    if (typeof raw !== "string") return;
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
    for (const peer of this.peers()) {
      if (peer !== ws) {
        send(peer, { action, time: message.time, paused: message.paused });
      }
    }

    // Persist so that the room survives hibernation and eviction.
    await this.state.storage.put("room", this.room);
  }

  async webSocketClose(ws: WebSocket, code: number): Promise<void> {
    // 1005, 1006 and 1015 are reserved and may not be sent in a close frame.
    this.close(ws, code === 1005 || code === 1006 || code === 1015 ? 1000 : code);
    await this.leave(ws);
  }

  async webSocketError(ws: WebSocket): Promise<void> {
    this.close(ws, 1011);
    await this.leave(ws);
  }

  private close(ws: WebSocket, code: number): void {
    try {
      ws.close(code);
    } catch {
      // Already closed.
    }
  }

  // Sockets that are still open, optionally without the one that is leaving.
  private peers(leaving?: WebSocket): WebSocket[] {
    return this.state
      .getWebSockets()
      .filter((ws) => ws !== leaving && ws.readyState === WebSocket.READY_STATE_OPEN);
  }

  private sendWelcome(ws: WebSocket): void {
    if (!this.room) {
      send(ws, { action: "welcome", fresh: true, time: 0, paused: true });
      return;
    }
    send(ws, { action: "welcome", time: positionAt(this.room, Date.now()), paused: this.room.paused });
  }

  private broadcastPeers(peers: WebSocket[]): void {
    for (const peer of peers) {
      send(peer, { action: "peers", peers: peers.length });
    }
  }

  // When the last viewer leaves, freeze the position instead of letting it run.
  private async leave(ws: WebSocket): Promise<void> {
    const remaining = this.peers(ws);
    this.broadcastPeers(remaining);
    if (remaining.length === 0 && this.room) {
      const now = Date.now();
      this.room = { time: positionAt(this.room, now), paused: true, updatedAt: now };
      await this.state.storage.put("room", this.room);
    }
  }
}
