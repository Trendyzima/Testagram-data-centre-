> **ARCHITECTURE STATUS — HISTORICAL / SUPPORTING SOURCE INVENTORY ONLY (2026-12-21).** This repository does not own active Testagram production storage, media processing, notification, realtime, hosting or VPS operations. The authoritative product runtime is `Trendyzima/blogger-and-GitHub-` (Main Worker/Pages/D1); public member media remains in each member's own Blogger blog. Preserve this repository's historical designs and source for audit/reuse only. Do not provision VPS/VMs, node agents, Compose stacks, HLS services, independent databases, media origins or production routes from these files. GitHub Actions is the automation/orchestration plane, not a persistent runtime. Google AI, where approved, is integrated through Main's secured server-side adapter.

# Historical service catalogue — non-operational

**Read this file as an archive, not as an implementation or deployment guide.** Every service, ownership table, health check, database description, provider and deployment command below records a historical design or experiment. None of it authorizes provisioning, starting, publishing, routing, restoring or connecting an independent Testagram service.

The current product has one production runtime: `Trendyzima/blogger-and-GitHub-` (Cloudflare Worker/Pages/D1). There is no VPS dependency. GitHub Actions is the automation plane, not a persistent runtime. Each member's own Blogger blog remains the canonical public media origin. Google AI capabilities, where approved, are integrated through Main's secured server-side adapter.

Preserve this catalogue for audit and migration archaeology. Do not execute the legacy commands or use the historical "Implemented" labels as evidence of current deployment.
> **ARCHITECTURE STATUS — HISTORICAL / SUPPORTING SOURCE INVENTORY ONLY (2026-12-21).** This repository does not own active Testagram production storage, media processing, notification, realtime, hosting or VPS operations. The authoritative product runtime is `Trendyzima/blogger-and-GitHub-` (Main Worker/Pages/D1); public member media remains in each member's own Blogger blog. Preserve this repository's historical designs and source for audit/reuse only. Do not provision VPS/VMs, node agents, Compose stacks, HLS services, independent databases, media origins or production routes from these files. GitHub Actions is the automation/orchestration plane, not a persistent runtime. Google AI, where approved, is integrated through Main's secured server-side adapter.

# Testagram Platform Service Catalogue

Purpose: make service ownership, API contracts, health checks, data durability, and provider substitution explicit.

This catalogue separates the Testagram-owned service boundary from implementation details. Self-hosted means operated on Testagram-controlled compute; it does not eliminate power, bandwidth, domain, hardware replacement, or off-site backup costs.

## Layer 2 — platform services

| Capability | Service / implementation | API boundary | Health / readiness | Durable state | Status |
|---|---|---|---|---|---|
| Native identity and authentication | Testagram Backend native authentication and PostgreSQL session store | /api/auth/*, /api/identity/* | Native account/session health and controlled identity readiness | Backend-owned PostgreSQL identities, password hashes, email verification and sessions | Sole user/staff identity authority; external-provider fallback is not supported |
| Canonical product API | Testagram Backend `cmd/api` | `/api/*` | Backend private readiness and public liveness probes | Backend-owned PostgreSQL identities, sessions and product records | Sole public user/auth API; no external API gateway |
| Realtime edge transport | Testagram realtime Worker using Cloudflare Durable Objects | `/v1/realtime/*` | Not deployed or publicly routed until Backend ticket issuance and signed event publishing pass | Durable Objects are transient; PostgreSQL remains the source of truth | Planned transport only; not an identity provider or message database |
| Media authorization and storage | Backend authorization plus Testagram Data Centre media service | Backend-defined media routes and private media lifecycle API | media /healthz and /readyz | Originals, object metadata and replica ledger | Testagram-owned service; physical providers remain private adapters |
| Rate limiting | Backend-native PostgreSQL fixed-window counters | `testagram_auth.rate_limits` | PostgreSQL readiness | PostgreSQL rows with bounded expiry cleanup | Implemented in Backend; no external cache service |
| Durable asynchronous work | Owning service's PostgreSQL transactional outbox and idempotent worker | Domain-specific outbox/lease contracts | Owning service readiness and oldest-pending metrics | PostgreSQL outbox rows are authoritative | No generic queue API |
| Feature configuration | Testagram platform API backed by PostgreSQL | /v1/config/set, public /v1/config/{key} | /readyz | Versioned PostgreSQL rows | Implemented |
| Events/audit | Testagram platform API backed by PostgreSQL | /v1/events, /v1/audit | /readyz | PostgreSQL rows; retention policy required | Implemented |
| Video processing | Testagram video API and FFmpeg worker | /v1/videos*, /v1/channels*, /v1/feed | API /healthz and /readyz; worker readiness endpoint | Original files and job state durable; HLS/posters rebuildable | Implemented; load/resource testing required |
| Notifications | Testagram notification API | /v1/devices, /v1/notifications, /v1/stream | /healthz, /readyz | Preferences and delivery state durable; streams can be transient | Implemented; delivery channels are adapters |
| Maintenance jobs | Testagram worker | Internal maintenance loop | /healthz, /readyz | PostgreSQL remains source of truth | Implemented |
| Distributed compute | Testagram control plane and node agent | Authenticated control-plane API; outbound node channel | control plane /healthz and /readyz | Node/workload state in PostgreSQL; scratch is disposable | Baseline implemented; keep control endpoints private |
| Hosting control plane | Testagram control-plane hosting API | /v1/hosting/domains, /v1/hosting/deployments, /v1/hosting/nodes, /v1/hosting/usage | /v1/hosting/health plus /healthz and /readyz | PostgreSQL hosting schema; workload state in PostgreSQL | API implemented in progress; DNS records are operator-applied, activation verifies origin IP, Caddy on-demand TLS is gated by active reservations; secret resolver is not implemented |
| Search | PostgreSQL search first; optional search engine behind adapter | App-owned search interface | Adapter-specific readiness probe | Index is rebuildable; canonical content in PostgreSQL | Architecture target; no separate search engine claimed |
| Email | Durable transactional outbox plus SMTP/provider adapter | Domain-specific outbox worker | Worker readiness and adapter probe | Outbox and retry state durable | Adapter boundary planned |
| AI | Local inference adapter plus optional external provider adapters | Versioned AI gateway contract to finalize | Model availability, timeout, worker backlog | Outputs/embeddings follow retention policy | Architecture target; no local GPU service claimed |
| Deployment/monitoring | Compose/systemd, Caddy, Prometheus-compatible metrics | Deployment and scrape interfaces | Container checks, HTTP probes, metrics | Secured config, rotated logs, defined metrics retention | Partial and host-specific |

## Layer 3 — infrastructure

| Infrastructure | Contract | Durable data | Required controls |
|---|---|---|---|
| Compute | Docker Compose; optional authenticated node agents | Workload definitions and node records in PostgreSQL | CPU/memory/PID limits, least privilege, pinned images, patching |
| Networking/TLS | Caddy ingress and private Docker networks | Persistent certificate state | Only intended public ports; renewal monitoring |
| PostgreSQL | PostgreSQL wire protocol on private network | Primary relational data | Authenticated access, migration checks, WAL-aware backup, restore drills |
| Object storage | S3-compatible adapter or local filesystem adapter | Original media and object metadata | Private by default, signed access, checksums, quotas, restore tests |
| PostgreSQL rate-limit storage | Native PostgreSQL UPSERT against bounded security counters | No separate service; database readiness | Access controls, expiry cleanup, migration and restore tests |
| CDN/cache | Caddy/Nginx edge and local media cache | Cache disposable | Never cache authenticated API responses; invalidation; immutable public assets only |
| Backups | Database, object data, configuration and key escrow | Off-host copies required for disaster recovery | Encryption, access control, retention, checksums, regular restore tests |
| Domains/DNS | Authoritative DNS provider or self-hosted DNS | Zone export and registrar recovery data | Domain registration remains a cost; self-hosting DNS does not make registration free |

## Common API and health conventions

- /healthz is liveness: process is alive and should not fail solely because a dependency is down.
- /readyz is readiness: required dependencies must respond within bounded timeouts.
- /metrics is private-network-only unless protected separately at the edge.
- JSON writes use bounded request bodies, stable status codes, and strict field validation where practical.
- Internal APIs require bearer credentials or stronger workload identity. Never ship internal tokens to browsers or mobile apps.

- Durable jobs use the owning service's PostgreSQL outbox, idempotency keys, leases, bounded retries and reconciliation; do not introduce a generic queue service.
- Cross-repository APIs require versioned contract tests. Cache clients, Redis/Valkey adapters, Upstash URLs and generic queue wrappers are excluded from the retained architecture.

## Hosting control plane implementation boundary

The private operator API is documented in [hosting-control-plane.yaml](openapi/hosting-control-plane.yaml). It reserves a subdomain beneath `TESTAGRAM_BASE_DOMAIN` only when `targetService` maps to an explicit `TESTAGRAM_DOMAIN_TARGETS` allowlist. DNS output is desired state only: it does not register a domain or modify authoritative DNS. After the operator applies the record and activation verifies it resolves to `TESTAGRAM_PUBLIC_ORIGIN_IP`, Caddy's catch-all tenant site proxies only active hostnames to allowlisted private origins and requests per-host HTTPS certificates through an on-demand authorization callback. No registrar API or automatic DNS write is included. Check the target service is reachable before activation; first-access TLS issuance still depends on public DNS reachability and ACME validation. Deployment scheduling pins an immutable image digest and reserves only capacity on a fresh node, counting active workload CPU/RAM reservations. Secret references are deliberately rejected until a real secret resolver exists; public environment keys that look secret-bearing are rejected.

The backup endpoints store manifests and verification/drill reports. A matching hash report is not by itself proof of disaster recovery; a trusted worker must read the backup and restore it to an isolated target before submitting the report. The CI contract tests do not yet substitute for a production backup restore drill.

## Migration and production cutover gate

Before moving production traffic, prove: (1) consistent database backup and isolated restore; (2) row counts/checksums and auth identity mapping; (3) RLS/policy parity including negative tests; (4) media object/byte counts, hashes, access behavior and signed URL expiry; (5) job idempotency/retries/restart recovery; (6) end-to-end login, refresh, logout, email-code, upload, read, delete and federation flows; (7) rollback steps and cutover window.

Do not delete or rename old volumes, buckets, databases, keys, or object directories during rebranding.