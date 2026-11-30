import assert from "node:assert/strict";
import { test } from "node:test";
import worker, {
  ConversationRoom,
  isAllowedOrigin,
  normalizeSignalFrame,
  verifyTicket,
} from "./index";

const encoder = new TextEncoder();
const secret = "testagram-realtime-test-secret-with-more-than-32-bytes";
const conversationID = "11111111-2222-4333-8444-555555555555";
const callID = "99999999-8888-4777-8666-555555555555";
const subject = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";

function b64url(value: Uint8Array): string {
  return Buffer.from(value).toString("base64url");
}

async function sign(secretValue: string, message: Uint8Array): Promise<string> {
  const key = await crypto.subtle.importKey(
    "raw", encoder.encode(secretValue), { name: "HMAC", hash: "SHA-256" }, false, ["sign"],
  );
  return b64url(new Uint8Array(await crypto.subtle.sign("HMAC", key, message)));
}

async function ticket(overrides: Record<string, unknown> = {}): Promise<string> {
  const now = Math.floor(Date.now() / 1000);
  const claims = {
    iss: "testagram-backend",
    aud: "testagram-realtime",
    sub: subject,
    conversation_id: callID,
    scope: "media:signal",
    jti: "0123456789abcdef0123456789abcdef",
    iat: now,
    exp: now + 120,
    ...overrides,
  };
  const encoded = b64url(encoder.encode(JSON.stringify(claims)));
  return encoded + "." + await sign(secret, encoder.encode(encoded));
}

test("Backend ticket verifies exact room, scope, issuer, lifetime and signature", async () => {
  const valid = await ticket();
  const claims = await verifyTicket(secret, valid, callID, "media:signal");
  assert.equal(claims?.sub, subject);
  assert.equal(claims?.scope, "media:signal");
  assert.equal(await verifyTicket(secret, valid, conversationID, "media:signal"), null);
  assert.equal(await verifyTicket(secret, valid, callID, "conversation:read"), null);
  const tamperedSignature = valid.slice(0, -1) + (valid.endsWith("A") ? "B" : "A");
  assert.equal(await verifyTicket(secret, tamperedSignature, callID, "media:signal"), null);
  const expired = await ticket({ exp: Math.floor(Date.now() / 1000) });
  assert.equal(await verifyTicket(secret, expired, callID, "media:signal"), null);
});

test("conversation tickets cannot open call rooms and call tickets cannot open message streams", async () => {
  const now = Math.floor(Date.now() / 1000);
  const payload = {
    iss: "testagram-backend", aud: "testagram-realtime", sub: subject,
    conversation_id: conversationID, scope: "conversation:read",
    jti: "abcdef0123456789abcdef0123456789", iat: now, exp: now + 120,
  };
  const encoded = b64url(encoder.encode(JSON.stringify(payload)));
  const signed = encoded + "." + await sign(secret, encoder.encode(encoded));
  assert.equal((await verifyTicket(secret, signed, conversationID, "conversation:read"))?.scope, "conversation:read");
  assert.equal(await verifyTicket(secret, signed, conversationID, "media:signal"), null);
});

test("browser origins are exact while native clients may omit Origin", () => {
  const allowed = "https://testagram.site,https://www.testagram.site,http://localhost:5173";
  assert.equal(isAllowedOrigin("https://testagram.site", allowed), true);
  assert.equal(isAllowedOrigin("https://www.testagram.site", allowed), true);
  assert.equal(isAllowedOrigin("https://evil.testagram.site", allowed), false);
  assert.equal(isAllowedOrigin("https://testagram.site.attacker.invalid", allowed), false);
  assert.equal(isAllowedOrigin("https://testagram.site/path", allowed), false);
  assert.equal(isAllowedOrigin("null", allowed), false);
  assert.equal(isAllowedOrigin(null, allowed), true);
  assert.equal(isAllowedOrigin("https://testagram.site", undefined), false);
});

test("signaling accepts bounded SDP and ICE only and stamps verified sender", () => {
  const offer = normalizeSignalFrame(JSON.stringify({ type: "offer", sdp: "v=0\\r\\n" }), subject);
  assert.equal(JSON.parse(offer ?? "null").sender_id, subject);
  assert.equal(JSON.parse(offer ?? "null").type, "offer");

  const candidate = normalizeSignalFrame(JSON.stringify({
    type: "candidate",
    candidate: { candidate: "candidate:1 1 UDP 1 192.0.2.1 1234 typ host", sdpMid: "0", sdpMLineIndex: 0 },
  }), subject);
  assert.equal(JSON.parse(candidate ?? "null").candidate.sdpMLineIndex, 0);
  assert.equal(normalizeSignalFrame(JSON.stringify({ type: "offer", sdp: "x".repeat(49 * 1024) }), subject), null);
  assert.equal(normalizeSignalFrame(JSON.stringify({ type: "join", user_id: subject }), subject), null);
});

test("call.ended closes only the call room and deduplicates signed outbox events", async () => {
  const storageValues = new Map<string, unknown>();
  let dedupeTTL: number | undefined;
  const sent: string[] = [];
  const socket = {
    closed: false,
    send(value: string) { sent.push(value); },
    close() { this.closed = true; },
    serializeAttachment() {},
    deserializeAttachment() { return { roomID: callID, subject, scope: "media:signal", expiresAt: Math.floor(Date.now() / 1000) + 120 }; },
  };
  const state = {
    storage: {
      async get(key: string) { return storageValues.get(key); },
      async put(key: string, value: unknown, options?: { expirationTtl?: number }) {
        storageValues.set(key, value);
        if (key.startsWith("event:")) dedupeTTL = options?.expirationTtl;
      },
      async setAlarm() {},
    },
    getWebSockets() { return socket.closed ? [] : [socket]; },
    acceptWebSocket() {},
  };
  const room = new ConversationRoom(state as unknown as DurableObjectState, {} as never);
  const event = {
    event_id: "call:" + callID + ":ended",
    conversation_id: conversationID,
    event_type: "call.ended",
    occurred_at: new Date().toISOString(),
    payload: { call_id: callID, ended_by: subject },
  };
  const request = () => new Request("https://realtime.internal/publish?room_id=" + callID, {
    method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(event),
  });
  const first = await room.fetch(request());
  const duplicate = await room.fetch(request());
  assert.equal(first.status, 200);
  assert.equal(duplicate.status, 200);
  assert.equal((await duplicate.json() as { duplicate: boolean }).duplicate, true);
  assert.equal(socket.closed, true);
  assert.equal(storageValues.get("ended"), true);
  assert.equal(dedupeTTL, 86400);
  assert.equal(sent.length, 1);
  assert.equal(JSON.parse(sent[0]).event_type, "call.ended");
  assert.equal(JSON.parse(sent[0]).payload.call_id, callID);
});

test("Backend call event publisher fans out to both conversation and call rooms", async () => {
  const event = {
    event_id: "call:" + callID + ":created",
    conversation_id: conversationID,
    event_type: "call.created",
    occurred_at: new Date().toISOString(),
    payload: { call_id: callID, kind: "video", caller_id: subject },
  };
  const raw = encoder.encode(JSON.stringify(event));
  const signature = await sign(secret, raw);
  const rooms: string[] = [];
  const env = {
    REALTIME_PUBLISH_SECRET: secret,
    REALTIME: {
      idFromName(roomID: string) { return roomID; },
      get(id: string) {
        return {
          async fetch(_url: string, init: RequestInit) {
            rooms.push(id);
            assert.equal(typeof init.body, "object");
            return new Response(JSON.stringify({ accepted: true }), { status: 200 });
          },
        };
      },
    },
  };
  const response = await worker.fetch(new Request("https://realtime.testagram.site/internal/v1/realtime/publish", {
    method: "POST",
    headers: { "x-testagram-signature": signature, "content-type": "application/json" },
    body: raw,
  }), env as never);
  assert.equal(response.status, 200);
  assert.deepEqual(rooms.sort(), [callID, conversationID].sort());
  const rejected = await worker.fetch(new Request("https://realtime.testagram.site/internal/v1/realtime/publish", {
    method: "POST",
    headers: { "x-testagram-signature": "invalid", "content-type": "application/json" },
    body: raw,
  }), env as never);
  assert.equal(rejected.status, 401);
});
