> **ARCHIVED / NOT A TESTAGRAM PRODUCTION SERVICE.** This realtime Worker is preserved as historical source for audit only. It is not an approved runtime or deployment target. The deployment claims and hostnames in the historical notes below are superseded: Main (`blogger-and-GitHub-`) owns production identity, authorization, messaging APIs and runtime; do not deploy this Worker, provision its Durable Objects, or restore the retired `testagram.site` route. The obsolete route has been removed from `wrangler.toml`. Any future realtime capability must be implemented through a separately reviewed Main-owned design and versioned API contract.

# Testagram realtime edge (Cloudflare Durable Objects)

This Worker is a transport layer only. Testagram Backend native authentication and PostgreSQL session state establish user identity; Backend remains the authorization and canonical data authority; the configured PostgreSQL conversation store holds durable conversations and messages. Durable Objects coordinate live WebSocket sessions and fan-out, not canonical message history.

## Security contract

- Browser connects to /v1/realtime/conversations/{conversation_id} with an Authorization Bearer ticket minted by Backend.
- Ticket is HMAC-SHA256 signed by Backend and contains issuer, audience, subject, conversation ID, scope, issued-at, expiry and random token ID.
- Tickets are conversation-scoped, expire within five minutes, and are never placed in query strings.
- Browser clients must present one of the exact configured origins. Native clients may omit the Origin header, but still require a valid short-lived Backend-signed ticket before upgrade.
- Browser WebSockets are receive-only except for ping frames. Message creation/edit/delete must use Backend APIs, where membership, blocks, visibility, idempotency and durable Neon writes are enforced.
- Backend publishes only after its Neon transaction commits, using an HMAC signature over the exact raw event body.
- The Worker rejects unsigned publish requests, streams request bodies with a 64 KiB cap, and limits each user to five concurrent sockets per conversation.
- Events carry stable event_id values. Clients must deduplicate event IDs because Backend retries can result in repeated delivery.
- Do not log tickets, signatures, private message payloads or secrets.

## Secrets

Configure these as Cloudflare Worker secrets, never in wrangler.toml:
- REALTIME_TICKET_SECRET: same random 32+ character secret used by Backend ticket issuance.
- REALTIME_PUBLISH_SECRET: separate random 32+ character secret used by Backend event signing.

Set REALTIME_ALLOWED_ORIGINS to the exact approved Testagram web origins. The committed values are development placeholders and must be reviewed before deployment.

## Deployment status

The Wrangler configuration declares the canonical `realtime.testagram.site/*` route. Source changes and dry-run CI do not deploy the Worker or prove DNS/TLS or runtime availability.

A guarded GitHub Actions workflow, `Deploy Testagram Realtime Worker`, is the production deployment path. It requires an explicit `confirm_production_deploy=true` dispatch and the production environment. Configure these GitHub environment secrets before dispatch:

- `CLOUDFLARE_API_TOKEN`: scoped to deploy Workers and manage the configured route.
- `REALTIME_TICKET_SECRET`: exactly the same 32+ byte secret as Backend.
- `REALTIME_PUBLISH_SECRET`: exactly the same 32+ byte secret as Backend and distinct from the ticket secret.

The workflow runs the Worker tests and Wrangler dry-run before deploying, then installs both secrets into Cloudflare without printing them. The Wrangler config pins the exact browser origins. DNS/TLS, custom-domain routing, Backend secret equality, abuse controls, metrics and load tests still require separate runtime acceptance. Do not claim production realtime readiness until those checks pass.


## Authenticated call signaling rooms

The same Durable Object service also provides a short-lived, Backend-authorized signaling room for one-to-one calls:

- GET /v1/realtime/rooms/{call_id} upgrades to WebSocket only when the ticket subprotocol is present.
- Backend issues the media:signal ticket only after validating the Testagram-native access session and verifying an active call participant in PostgreSQL. Tickets are short-lived, bound to the call ID and canonical Testagram user UUID, and are never accepted from a browser-supplied user ID.
- The room accepts only bounded offer, answer, and ICE candidate frames. The Worker stamps the sender identity from the verified ticket and relays to other sockets in the same room.
- The Worker rejects oversized, malformed, unsupported, cross-scope and unauthenticated frames. It never persists SDP, ICE candidates, chat plaintext, or application records.
- Call creation is currently constrained by Backend to exactly two active conversation members because this transport is peer-to-peer, not an SFU. Group audio Spaces still require a dedicated multi-party media transport; this signaling room must not be used as a substitute for an SFU.
- Durable messages and call state remain in Backend/Neon. This Worker is ephemeral signaling only; clients cannot write messages through it.

Conversation subscriptions continue to use the separate conversation:read scope and remain receive-only. A media ticket cannot access the conversation event route, and a conversation ticket cannot open a media signaling room.


## Current one-to-one WebRTC transport integration

The signaling room accepts call lifecycle events published from the Backend transactional outbox: `call.created`, `call.participant.joined`, `call.participant.left` and `call.ended`. These events are advisory delivery; PostgreSQL remains authoritative for call state and participant membership.

Backend issues `media:signal` tickets bound to the call UUID only after the authenticated user is an active participant. The client connects to `/v1/realtime/rooms/{call_id}` and exchanges bounded SDP offer/answer and ICE candidate frames. The signaling worker stamps sender identity from the signed ticket; clients cannot choose their sender ID. Backend also issues expiring coturn REST credentials, not static TURN passwords.

The media path uses WebRTC DTLS-SRTP transport encryption. **This is not Testagram end-to-end encryption**: the current release metadata must continue to report `e2ee_enabled=false`. Do not display an E2EE lock claim. TURN endpoints and the shared secret must be provisioned separately, with UDP relay ports and TLS/TCP fallback reachable from the public internet. No call may be created if Backend cannot issue both scoped signaling tickets and time-limited TURN credentials.

Peer-to-peer call sessions are limited to two participants. Audio Spaces and multi-party calls require a separately deployed SFU and are not enabled by this signaling room.
