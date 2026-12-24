> **ARCHIVED / NOT A TESTAGRAM PRODUCTION SERVICE.** This standalone component is preserved for forensic comparison only. It is not an approved runtime, database, identity authority, notification service, compute scheduler, storage node or deployment target. Do not start, deploy, enroll or wire it into production. Main/Cloudflare owns product state, identity, authorization, notifications, configuration and deployment. The only permitted VPS workload is the separate metadata-only Blogger feed ingestion worker in `Trendyzima/Testagram-backend-`, with a maximum four-hour scratch TTL and no video-byte storage, processing or serving.

The former PostgreSQL-backed platform configuration, audit and event API is not a production platform service. Main owns configuration, audit state and product event handling in Cloudflare/D1.

# Testagram Platform Core

Testagram-owned internal platform layer for feature configuration and platform telemetry/audit records.

- PostgreSQL-backed public, non-secret feature configuration.
- PostgreSQL-backed event and audit records with durable idempotency keys, payload-conflict detection and retry-safe ingestion.
- Prometheus-compatible write counters.
- Readiness checks against PostgreSQL only.

The service is private-network only. Internal endpoints require
`Authorization: Bearer $PLATFORM_INTERNAL_TOKEN` plus the required `X-Testagram-API-Version: 1` header on every protected write.

This service intentionally has no cache, Redis/Valkey, Upstash, or queue dependency.
Durable asynchronous work is owned by the service that owns the corresponding
transactional outbox and uses PostgreSQL-backed leases there; do not add a generic
cache or queue abstraction as a substitute.
