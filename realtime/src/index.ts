export interface Env {
  REALTIME: DurableObjectNamespace;
  REALTIME_TICKET_SECRET: string;
  REALTIME_PUBLISH_SECRET: string;
  REALTIME_ALLOWED_ORIGINS: string;
}

type TicketClaims = {
  iss: string;
  aud: string;
  sub: string;
  conversation_id: string;
  scope: "conversation:read" | "media:signal";
  jti: string;
  iat: number;
  exp: number;
};

type EventType =
  | "message.created" | "message.updated" | "message.deleted" | "conversation.updated"
  | "call.created" | "call.participant.joined" | "call.participant.left" | "call.ended";

type RealtimeEvent = {
  event_id: string;
  conversation_id: string;
  event_type: EventType;
  occurred_at: string;
  payload: Record<string, unknown>;
};

type SocketAttachment = {
  roomID: string;
  subject: string;
  scope: "conversation:read" | "media:signal";
  expiresAt: number;
  windowStartedAt: number;
  windowMessageCount: number;
};

const MAX_EVENT_BYTES = 64 * 1024;
const MAX_SIGNAL_BYTES = 64 * 1024;
const MAX_SDP_BYTES = 48 * 1024;
const MAX_CONNECTIONS_PER_USER = 5;
const MAX_MEDIA_PARTICIPANTS = 2;
const MAX_MESSAGES_PER_WINDOW = 100;
const MESSAGE_WINDOW_MS = 10_000;
const ROOM_ID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;
const EVENT_TYPES = new Set<EventType>([
  "message.created", "message.updated", "message.deleted", "conversation.updated",
  "call.created", "call.participant.joined", "call.participant.left", "call.ended",
]);
const encoder = new TextEncoder();
const decoder = new TextDecoder();

function json(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), {
    status,
    headers: {
      "content-type": "application/json; charset=utf-8",
      "cache-control": "no-store",
      "x-content-type-options": "nosniff",
    },
  });
}

function b64urlToBytes(value: string): Uint8Array {
  if (!value || !/^[A-Za-z0-9_-]+$/.test(value)) throw new Error("invalid base64url");
  const padded = value.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - value.length % 4) % 4);
  const binary = atob(padded);
  // Reject alternate base64url spellings with non-zero unused pad bits. Without
  // this round-trip check, changing the final token character can decode to the
  // same signature bytes and make a tampered ticket appear unchanged.
  const canonical = btoa(binary).replace(/\\+/g, "-").replace(/\\//g, "_").replace(/=+$/g, "");
  if (canonical !== value) throw new Error("non-canonical base64url");
  return Uint8Array.from(binary, (character) => character.charCodeAt(0));
}

export function isAllowedOrigin(origin: string | null, configuredOrigins: string | undefined): boolean {
  // Native clients may omit Origin. Browser clients must match one exact origin.
  if (origin == null || origin === "") return true;
  if (origin === "null" || !configuredOrigins) return false;
  let parsed: URL;
  try { parsed = new URL(origin); } catch { return false; }
  if (parsed.origin !== origin || parsed.username || parsed.password ||
      parsed.pathname !== "/" || parsed.search || parsed.hash ||
      (parsed.protocol !== "https:" &&
        !(parsed.protocol === "http:" && ["localhost", "127.0.0.1"].includes(parsed.hostname)))) {
    return false;
  }
  return configuredOrigins.split(",").map((value) => value.trim()).filter(Boolean).includes(origin);
}

async function verifyHmac(secret: string, message: Uint8Array, signature: string): Promise<boolean> {
  if (typeof secret !== "string" || encoder.encode(secret).byteLength < 32 ||
      /[\r\n]/.test(secret) || !signature || signature.length > 128) return false;
  try {
    const key = await crypto.subtle.importKey(
      "raw", encoder.encode(secret), { name: "HMAC", hash: "SHA-256" }, false, ["verify"],
    );
    return await crypto.subtle.verify("HMAC", key, b64urlToBytes(signature), message);
  } catch {
    return false;
  }
}

export async function verifyTicket(
  secret: string,
  token: string,
  expectedRoomID: string,
  expectedScope: TicketClaims["scope"],
  nowSeconds = Math.floor(Date.now() / 1000),
): Promise<TicketClaims | null> {
  if (typeof token !== "string" || token.length > 8192 ||
      !ROOM_ID_PATTERN.test(expectedRoomID) ||
      !["conversation:read", "media:signal"].includes(expectedScope)) return null;
  const parts = token.split(".");
  if (parts.length !== 2 || parts[0].length > 4096 || parts[1].length > 128) return null;
  if (!(await verifyHmac(secret, encoder.encode(parts[0]), parts[1]))) return null;
  try {
    const claims = JSON.parse(decoder.decode(b64urlToBytes(parts[0]))) as Partial<TicketClaims>;
    if (
      claims.iss !== "testagram-backend" ||
      claims.aud !== "testagram-realtime" ||
      claims.scope !== expectedScope ||
      typeof claims.sub !== "string" || claims.sub.length < 1 || claims.sub.length > 128 ||
      claims.conversation_id !== expectedRoomID ||
      typeof claims.jti !== "string" || claims.jti.length < 8 || claims.jti.length > 128 ||
      !Number.isSafeInteger(claims.iat) || !Number.isSafeInteger(claims.exp) ||
      (claims.iat as number) > nowSeconds + 30 ||
      (claims.exp as number) <= nowSeconds ||
      (claims.exp as number) <= (claims.iat as number) ||
      (claims.exp as number) - (claims.iat as number) > 300
    ) return null;
    return claims as TicketClaims;
  } catch {
    return null;
  }
}

export function normalizeSignalFrame(value: unknown, senderID: string): string | null {
  if (typeof value !== "string" || encoder.encode(value).byteLength > MAX_SIGNAL_BYTES) return null;
  let message: Record<string, unknown>;
  try {
    const decoded = JSON.parse(value) as unknown;
    if (!decoded || typeof decoded !== "object" || Array.isArray(decoded)) return null;
    message = decoded as Record<string, unknown>;
  } catch {
    return null;
  }

  if (message.type === "offer" || message.type === "answer") {
    if (typeof message.sdp !== "string" || message.sdp.length < 1 ||
        encoder.encode(message.sdp).byteLength > MAX_SDP_BYTES || message.sdp.includes(String.fromCharCode(0))) return null;
    return JSON.stringify({ type: message.type, sdp: message.sdp, sender_id: senderID });
  }

  if (message.type === "candidate") {
    const candidate = message.candidate;
    if (!candidate || typeof candidate !== "object" || Array.isArray(candidate)) return null;
    const item = candidate as Record<string, unknown>;
    if (typeof item.candidate !== "string" || item.candidate.length < 1 ||
        encoder.encode(item.candidate).byteLength > 4096 ||
        (item.sdpMid != null && (typeof item.sdpMid !== "string" || item.sdpMid.length > 128)) ||
        (item.sdpMLineIndex != null && (!Number.isInteger(item.sdpMLineIndex) ||
          (item.sdpMLineIndex as number) < 0 || (item.sdpMLineIndex as number) > 64)) ||
        (item.usernameFragment != null &&
          (typeof item.usernameFragment !== "string" || item.usernameFragment.length > 256))) return null;
    return JSON.stringify({
      type: "candidate",
      candidate: {
        candidate: item.candidate,
        sdpMid: item.sdpMid ?? null,
        sdpMLineIndex: item.sdpMLineIndex ?? null,
        usernameFragment: item.usernameFragment ?? null,
      },
      sender_id: senderID,
    });
  }
  return null;
}

async function readBoundedBody(request: Request, maximum: number): Promise<Uint8Array> {
  const reader = request.body?.getReader();
  if (!reader) return new Uint8Array();
  const chunks: Uint8Array[] = [];
  let total = 0;
  try {
    while (true) {
      const part = await reader.read();
      if (part.done) break;
      total += part.value.byteLength;
      if (total > maximum) {
        await reader.cancel();
        throw new Error("request body too large");
      }
      chunks.push(part.value);
    }
  } finally {
    try { reader.releaseLock(); } catch { /* reader already released */ }
  }
  const result = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    result.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return result;
}

function activeMediaSubjects(sockets: WebSocket[], nowSeconds = Math.floor(Date.now() / 1000)): Set<string> {
  const subjects = new Set<string>();
  for (const socket of sockets) {
    const attachment = socket.deserializeAttachment() as SocketAttachment | null;
    if (attachment?.scope === "media:signal" && attachment.expiresAt > nowSeconds && attachment.subject) {
      subjects.add(attachment.subject);
    }
  }
  return subjects;
}

function countUserSockets(sockets: WebSocket[], subject: string): number {
  return sockets.filter((socket) => {
    const attachment = socket.deserializeAttachment() as SocketAttachment | null;
    return attachment?.subject === subject && attachment.expiresAt > Math.floor(Date.now() / 1000);
  }).length;
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const url = new URL(request.url);

    if (url.pathname === "/internal/v1/realtime/publish") {
      if (request.method !== "POST") return json({ error: "method_not_allowed" }, 405);
      let raw: Uint8Array;
      try { raw = await readBoundedBody(request, MAX_EVENT_BYTES); }
      catch { return json({ error: "event_body_too_large" }, 413); }
      if (raw.byteLength === 0) return json({ error: "event_body_empty" }, 400);
      const signature = request.headers.get("x-testagram-signature") ?? "";
      if (!(await verifyHmac(env.REALTIME_PUBLISH_SECRET, raw, signature))) return json({ error: "publish_signature_invalid" }, 401);

      let event: RealtimeEvent;
      try { event = JSON.parse(decoder.decode(raw)) as RealtimeEvent; }
      catch { return json({ error: "publish_json_invalid" }, 400); }
      if (
        !event || typeof event.event_id !== "string" || event.event_id.length < 1 || event.event_id.length > 256 ||
        typeof event.conversation_id !== "string" || !ROOM_ID_PATTERN.test(event.conversation_id) ||
        typeof event.event_type !== "string" || !EVENT_TYPES.has(event.event_type) ||
        typeof event.occurred_at !== "string" ||
        !event.payload || typeof event.payload !== "object" || Array.isArray(event.payload)
      ) return json({ error: "publish_event_invalid" }, 400);

      const roomIDs = new Set<string>([event.conversation_id]);
      if (event.event_type.startsWith("call.")) {
        const callID = event.payload.call_id;
        if (typeof callID !== "string" || !ROOM_ID_PATTERN.test(callID)) return json({ error: "publish_call_id_invalid" }, 400);
        roomIDs.add(callID);
      }

      const results = await Promise.all([...roomIDs].map((roomID) => {
        const id = env.REALTIME.idFromName(roomID);
        const stub = env.REALTIME.get(id);
        const internal = new URL("https://realtime.internal/publish");
        internal.searchParams.set("room_id", roomID);
        return stub.fetch(internal.toString(), {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: raw,
        });
      }));
      if (results.some((result) => !result.ok)) {
        return json({ error: "publish_delivery_failed" }, 503);
      }
      return json({ accepted: true, rooms: results.length }, 200);
    }

    const match = url.pathname.match(/^\/v1\/realtime\/(conversations|rooms)\/([0-9a-f-]{36})$/i);
    if (!match) return json({ error: "not_found" }, 404);
    if (request.method !== "GET" || request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return json({ error: "websocket_upgrade_required" }, 426);
    }
    const roomID = match[2];
    if (!ROOM_ID_PATTERN.test(roomID)) return json({ error: "invalid_room_id" }, 400);
    if (!isAllowedOrigin(request.headers.get("Origin"), env.REALTIME_ALLOWED_ORIGINS)) {
      return json({ error: "websocket_origin_not_allowed" }, 403);
    }

    const offeredProtocols = (request.headers.get("Sec-WebSocket-Protocol") ?? "")
      .split(",").map((value) => value.trim()).filter(Boolean);
    const protocol = "testagram.realtime.v1";
    const ticketProtocols = offeredProtocols.filter((value) => value.startsWith("ticket."));
    if (!offeredProtocols.includes(protocol) || ticketProtocols.length !== 1) {
      return json({ error: "realtime_protocol_and_ticket_required" }, 401);
    }
    const expectedScope = match[1] === "rooms" ? "media:signal" : "conversation:read";
    const claims = await verifyTicket(
      env.REALTIME_TICKET_SECRET,
      ticketProtocols[0].slice("ticket.".length),
      roomID,
      expectedScope,
    );
    if (!claims) return json({ error: "realtime_ticket_invalid_or_expired" }, 401);

    const id = env.REALTIME.idFromName(roomID);
    const internal = new URL("https://realtime.internal/connect");
    internal.searchParams.set("room_id", roomID);
    return env.REALTIME.get(id).fetch(internal.toString(), {
      method: "GET",
      headers: {
        Upgrade: "websocket",
        "Sec-WebSocket-Protocol": protocol,
        "x-testagram-subject": claims.sub,
        "x-testagram-scope": claims.scope,
        "x-testagram-expires-at": String(claims.exp),
      },
    });
  },
};

export class ConversationRoom {
  private readonly state: DurableObjectState;

  constructor(state: DurableObjectState, _env: Env) {
    this.state = state;
  }

  async fetch(request: Request): Promise<Response> {
    const url = new URL(request.url);
    const roomID = url.searchParams.get("room_id") ?? "";
    if (!ROOM_ID_PATTERN.test(roomID)) return json({ error: "invalid_room_id" }, 400);

    if (url.pathname === "/connect") {
      if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") return json({ error: "websocket_required" }, 426);
      const subject = request.headers.get("x-testagram-subject") ?? "";
      const scope = request.headers.get("x-testagram-scope") ?? "";
      const expiresAt = Number(request.headers.get("x-testagram-expires-at") ?? "0");
      if (!subject || subject.length > 128 ||
          !["conversation:read", "media:signal"].includes(scope) ||
          !Number.isSafeInteger(expiresAt) || expiresAt <= Math.floor(Date.now() / 1000)) {
        return json({ error: "verified_identity_missing_or_expired" }, 401);
      }
      if (scope === "media:signal" && await this.state.storage.get("ended") === true) {
        return json({ error: "call_ended" }, 410);
      }

      const sockets = this.state.getWebSockets(roomID);
      if (countUserSockets(sockets, subject) >= MAX_CONNECTIONS_PER_USER) {
        return json({ error: "connection_limit_reached" }, 429);
      }
      if (scope === "media:signal") {
        const participants = activeMediaSubjects(sockets);
        if (!participants.has(subject) && participants.size >= MAX_MEDIA_PARTICIPANTS) {
          return json({ error: "call_room_full" }, 409);
        }
      }

      const pair = new WebSocketPair();
      const client = pair[0];
      const server = pair[1];
      server.serializeAttachment({
        roomID, subject, scope, expiresAt,
        windowStartedAt: Date.now(),
        windowMessageCount: 0,
      } satisfies SocketAttachment);
      this.state.acceptWebSocket(server, [roomID]);
      await this.scheduleExpiryAlarm();
      if (scope === "media:signal") this.broadcastRoomPresence(roomID);
      return new Response(null, {
        status: 101,
        webSocket: client,
        headers: { "Sec-WebSocket-Protocol": "testagram.realtime.v1" },
      });
    }

    if (url.pathname === "/publish" && request.method === "POST") {
      const raw = new Uint8Array(await request.arrayBuffer());
      if (raw.byteLength === 0 || raw.byteLength > MAX_EVENT_BYTES) return json({ error: "invalid_event_size" }, 413);
      let event: RealtimeEvent;
      try { event = JSON.parse(decoder.decode(raw)) as RealtimeEvent; }
      catch { return json({ error: "invalid_event" }, 400); }
      if (!event.event_id || !event.event_type || !event.conversation_id ||
          typeof event.payload !== "object" || event.payload === null) {
        return json({ error: "invalid_event_envelope" }, 400);
      }

      const dedupeKey = "event:" + event.event_id;
      if (await this.state.storage.get(dedupeKey) !== undefined) {
        return json({ accepted: true, duplicate: true, delivered: 0 }, 200);
      }
      await this.state.storage.put(dedupeKey, Date.now(), { expirationTtl: 86400 });

      if (event.event_type === "call.ended" && event.payload.call_id === roomID) {
        await this.state.storage.put("ended", true);
        const envelope = JSON.stringify({
          type: "event",
          event_id: event.event_id,
          event_type: event.event_type,
          occurred_at: event.occurred_at,
          payload: event.payload,
        });
        let delivered = 0;
        for (const socket of this.state.getWebSockets(roomID)) {
          const attachment = socket.deserializeAttachment() as SocketAttachment | null;
          if (attachment?.scope !== "media:signal" ||
              attachment.expiresAt <= Math.floor(Date.now() / 1000)) continue;
          try {
            socket.send(envelope);
            delivered++;
          } catch {
            /* Close below; the peer must not retain an orphaned call socket. */
          }
          try { socket.close(4000, "call_ended"); } catch { /* already closed */ }
        }
        return json({ accepted: true, ended: true, delivered }, 200);
      }

      const envelope = JSON.stringify({
        type: "event",
        event_id: event.event_id,
        event_type: event.event_type,
        occurred_at: event.occurred_at,
        payload: event.payload,
      });
      let delivered = 0;
      for (const socket of this.state.getWebSockets(roomID)) {
        const attachment = socket.deserializeAttachment() as SocketAttachment | null;
        if (!attachment || attachment.expiresAt <= Math.floor(Date.now() / 1000)) continue;
        try { socket.send(envelope); delivered++; }
        catch { try { socket.close(1011, "delivery_failed"); } catch { /* closed */ } }
      }
      return json({ accepted: true, delivered }, 200);
    }
    return json({ error: "not_found" }, 404);
  }

  private broadcastRoomPresence(roomID: string): void {
    const sockets = this.state.getWebSockets(roomID);
    const participants = activeMediaSubjects(sockets);
    const envelope = JSON.stringify({ type: "presence", participant_count: participants.size });
    for (const peer of sockets) {
      const attachment = peer.deserializeAttachment() as SocketAttachment | null;
      if (attachment?.scope !== "media:signal" || attachment.expiresAt <= Math.floor(Date.now() / 1000)) continue;
      try { peer.send(envelope); }
      catch { try { peer.close(1011, "presence_delivery_failed"); } catch { /* closed */ } }
    }
  }

  private async scheduleExpiryAlarm(): Promise<void> {
    const now = Math.floor(Date.now() / 1000);
    const expiries = this.state.getWebSockets().map((socket) => {
      const attachment = socket.deserializeAttachment() as SocketAttachment | null;
      return attachment?.expiresAt ?? 0;
    }).filter((expiry) => expiry > now);
    if (expiries.length === 0) return;
    await this.state.storage.setAlarm(Math.min(...expiries) * 1000);
  }

  async alarm(): Promise<void> {
    const now = Math.floor(Date.now() / 1000);
    for (const socket of this.state.getWebSockets()) {
      const attachment = socket.deserializeAttachment() as SocketAttachment | null;
      if (!attachment || attachment.expiresAt <= now) {
        try { socket.close(4003, "ticket_expired"); } catch { /* closed */ }
      }
    }
    await this.scheduleExpiryAlarm();
  }

  webSocketMessage(socket: WebSocket, message: string | ArrayBuffer): void {
    const attachment = socket.deserializeAttachment() as SocketAttachment | null;
    if (!attachment || attachment.expiresAt <= Math.floor(Date.now() / 1000)) {
      try { socket.close(4003, "ticket_expired"); } catch { /* closed */ }
      return;
    }
    const now = Date.now();
    if (now - attachment.windowStartedAt > MESSAGE_WINDOW_MS) {
      attachment.windowStartedAt = now;
      attachment.windowMessageCount = 0;
    }
    attachment.windowMessageCount++;
    if (attachment.windowMessageCount > MAX_MESSAGES_PER_WINDOW) {
      socket.serializeAttachment(attachment);
      try { socket.close(4008, "signal_rate_limited"); } catch { /* closed */ }
      return;
    }
    socket.serializeAttachment(attachment);

    const raw = typeof message === "string" ? message :
      message instanceof ArrayBuffer ? decoder.decode(message) : "";
    if (encoder.encode(raw).byteLength > MAX_SIGNAL_BYTES) {
      try { socket.close(1009, "signal_frame_too_large"); } catch { /* closed */ }
      return;
    }

    if (attachment.scope === "conversation:read") {
      if (raw === JSON.stringify({ type: "ping" })) {
        try { socket.send(JSON.stringify({ type: "pong", at: new Date().toISOString() })); } catch { /* closed */ }
        return;
      }
      try { socket.close(1008, "conversation_stream_is_read_only"); } catch { /* closed */ }
      return;
    }

    const normalized = normalizeSignalFrame(raw, attachment.subject);
    if (!normalized) {
      try { socket.close(1008, "unsupported_signaling_frame"); } catch { /* closed */ }
      return;
    }
    for (const peer of this.state.getWebSockets(attachment.roomID)) {
      if (peer === socket) continue;
      const peerAttachment = peer.deserializeAttachment() as SocketAttachment | null;
      if (peerAttachment?.scope !== "media:signal" ||
          peerAttachment.expiresAt <= Math.floor(Date.now() / 1000) ||
          peerAttachment.subject === attachment.subject) continue;
      try { peer.send(normalized); }
      catch { try { peer.close(1011, "signal_delivery_failed"); } catch { /* closed */ } }
    }
  }

  webSocketClose(socket: WebSocket, code: number, reason: string, _wasClean: boolean): void {
    const attachment = socket.deserializeAttachment() as SocketAttachment | null;
    try { socket.close(code, reason); } catch { /* closed */ }
    if (attachment?.scope === "media:signal" && attachment.roomID) this.broadcastRoomPresence(attachment.roomID);
    void this.scheduleExpiryAlarm();
  }

  webSocketError(socket: WebSocket): void {
    const attachment = socket.deserializeAttachment() as SocketAttachment | null;
    try { socket.close(1011, "websocket_error"); } catch { /* closed */ }
    if (attachment?.scope === "media:signal" && attachment.roomID) this.broadcastRoomPresence(attachment.roomID);
    void this.scheduleExpiryAlarm();
  }
}
