export interface Env {
  ROOMS: DurableObjectNamespace;
}

interface SyncPayload {
  action: "pause" | "seek" | "state" | "hello";
  time: number;
  paused: boolean;
  ts: number;
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const url = new URL(request.url);
    const match = url.pathname.match(/^\/room\/([a-zA-Z0-9_-]{1,64})$/);
    if (!match) {
      return new Response("Use /room/<room-id> with WebSocket", { status: 400 });
    }

    const roomId = match[1];
    const id = env.ROOMS.idFromName(roomId);
    const stub = env.ROOMS.get(id);
    return stub.fetch(request);
  },
};

export class RoomDO {
  private state: DurableObjectState;
  private lastState: SyncPayload = {
    action: "state",
    time: 0,
    paused: true,
    ts: Date.now(),
  };

  constructor(state: DurableObjectState) {
    this.state = state;
    this.state.blockConcurrencyWhile(async () => {
      const saved = await this.state.storage.get<SyncPayload>("lastState");
      if (saved) {
        this.lastState = saved;
      }
    });
  }

  async fetch(request: Request): Promise<Response> {
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected WebSocket upgrade", { status: 426 });
    }

    const pair = new WebSocketPair();
    const [client, server] = Object.values(pair);

    // Hibernation API: وقتی رویدادی نیست، DO خواب می‌رود و هزینه کمتری می‌خورد
    this.state.acceptWebSocket(server);

    // ارسال آخرین وضعیت اتاق به کاربر تازه‌وارد
    server.send(JSON.stringify(this.lastState));

    return new Response(null, { status: 101, webSocket: client });
  }

  async webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): Promise<void> {
    if (typeof message !== "string") return;

    let payload: SyncPayload;
    try {
      payload = JSON.parse(message) as SyncPayload;
    } catch {
      return;
    }

    if (!payload.action || typeof payload.time !== "number") return;

    this.lastState = {
      action: "state",
      time: Math.max(0, payload.time),
      paused: Boolean(payload.paused),
      ts: Date.now(),
    };

    // ذخیره سبکِ آخرین وضعیت برای join شدن‌های بعدی
    await this.state.storage.put("lastState", this.lastState);

    const out = JSON.stringify({
      action: payload.action,
      time: this.lastState.time,
      paused: this.lastState.paused,
      ts: this.lastState.ts,
    });

    for (const peer of this.state.getWebSockets()) {
      if (peer === ws) continue;
      try {
        peer.send(out);
      } catch {
        // سوکت‌های بسته را نادیده می‌گیریم
      }
    }
  }

  async webSocketClose(ws: WebSocket, code: number, reason: string): Promise<void> {
    ws.close(code, reason);
  }

  async webSocketError(ws: WebSocket): Promise<void> {
    try {
      ws.close(1011, "WebSocket error");
    } catch {
      // ignore
    }
  }
}