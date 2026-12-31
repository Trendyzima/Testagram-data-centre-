# Data Centre integration boundary

## Role

`Trendyzima/Testagram-data-centre-` is the tenth integrated organ in the new ten-repository Blueski/Testagram platform. It owns supporting data-lifecycle and resilience-conformance work: retention, expiry, deletion, recovery, privacy, resource-boundary and prohibited-runtime fixtures. The platform is greenfield; no legacy service or data is imported. Data Centre is not a product runtime, independent data centre, API server, database authority, identity authority, durable media origin, or production deployment target.

## Approved platform boundaries

- Main (`Trendyzima/blogger-and-GitHub-`) remains the sole production application/runtime, API, identity/session authority, Cloudflare Worker/Pages/D1 owner, social-state authority and deployment authority.
- Each member owns and publishes public media through their own connected Blogger blog. Blogger remains the durable public media origin.
- Cloudflare/D1 is the durable platform state layer. No Data Centre database, Postgres/Neon service, MinIO, R2/B2 bucket, or object-storage replica is introduced by this repository.
- The only permitted VPS role is the separately owned temporary video-feed ingestion/injection and staging worker in `Trendyzima/Testagram-backend-`: metadata-only, bounded quotas/spool, maximum four-hour TTL, delete after Main acknowledgement, no durable media bytes, no general-purpose backend. Data Centre does not run or own that VPS worker.
- Flutter consumes Main's reviewed API. Federation, CDN compatibility, ranking research and Community Notes remain separately owned by their core repositories.

## How Data Centre is fused

1. API contracts register Data Centre as the tenth integrated repository with a supporting conformance role.
2. Actions Rank checks Data Centre using a full immutable commit SHA and read-only checkout. The Data Centre's own mesh receiver may write only its event-specific metadata acknowledgment to its own `testagram-mesh-acknowledgments` branch using its repository-scoped token; it cannot write source files, other repositories, production state or secrets.
3. CI verifies retention/expiry/deletion/recovery/privacy/resource-boundary fixtures, proves archived infrastructure remains non-production and rejects activation of prohibited services.
4. New capabilities are implemented cleanly in their designated owning organ against published contracts; historical services and databases are not transplanted.
5. A fresh event must be accepted by all ten registered integration participants before the expanded CI mesh is described as complete.

## Historical source disposition

The repository contains older designs and implementations for:

- PostgreSQL/Neon-backed backend, notification and platform APIs, maintenance worker and realtime messaging;
- VPS node-control-plane, Android removable-storage node, Linux compute/storage agent and watchdog Compose activation;
- independent storage providers and object-storage media delivery;
- FFmpeg/HLS/video-worker processing;
- node-agent, Compose, VPS and self-hosted infrastructure;
- notification, AI and service gateway experiments.

These remain available for forensic comparison. The media service, standalone video platform and FFmpeg video worker now carry explicit archive-only banners. They are not approved runtime dependencies and must not be started, deployed, or wired into production as-is. The historical realtime Worker README's deployment instructions are superseded, and its obsolete `realtime.testagram.site` route has been removed from Wrangler configuration; the CI workflow is dry-run only. Their existence is not evidence of current deployment, health, security, data integrity, or operational readiness.

## Greenfield implementation rules

- Do not copy historical services or bring old database state into the new platform.
- Preserve historical source artifacts for audit; do not use them as runtime dependencies or data sources.
- Build new functionality in the designated owning repository with a versioned contract, privacy/security review and test coverage.
- Reuse existing Main implementations where present; do not duplicate endpoints, tables, workers or client features.
- Keep all credentials and user data out of CI events and receipts.
- No Data Centre runtime may be added to production without a separate explicit architecture decision.

## D1 continuity conformance

The supporting conformance suite also verifies the current write-continuity boundary across the owning repositories:

- Main's D1-backed service-event outbox, signed per-consumer delivery, digest-bound acknowledgments, lease fencing, retry ceiling, pending age, queue pressure, retry/dead-letter counts and acknowledgment failure metrics.
- Outbox retention: acknowledged event payloads are eligible for cleanup after seven days; dead-letter delivery records are retained for 30 days; pending, retrying and leased events are never silently evicted.
- The Backend journal's three-operation reaction, Blogger reconciliation and owner-scoped Blogger sync allowlist; Main-encrypted first-time grant ciphertext; separate Cloudflare Access credentials with timestamp/nonce replay protection; bounded public-only snapshots; and prohibition on direct D1/SQL access.
- Quota failback proof requiring fresh exact evidence, a new provider window, healthy primary probes and completed reconciliation; a clock rollover alone is insufficient.
- The API lifecycle event registry for Blogger reconciliation, D1 quota, VPS journal, replay and failback observations.
- Data Centre's continuing role as an offline, read-only conformance participant rather than a product runtime or second data authority.

Run locally with `MAIN_SOURCE_ROOT`, `BACKEND_SOURCE_ROOT` and `API_CONTRACT_ROOT` pointing to read-only source checkouts:

```sh
python3 scripts/validate-d1-continuity-boundary.py
```

The D1 continuity conformance workflow runs this check on changes. It does not deploy services, apply migrations, access production data, provision infrastructure or activate webhook endpoints.

## Completion criteria

Data Centre's repository-level integration is complete only when:
- its immutable source pin is current and verified;
- API registry and acknowledgment/event schemas include the tenth participant;
- Actions Rank boundary checks pass;
- all ten repositories accept the same fresh event and digest;
- the ten-organ architecture and Main-only runtime audit continue to pass.

A successful CI source audit is not proof of production deployment or ten-of-ten event delivery.
