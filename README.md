> **ARCHITECTURE STATUS — HISTORICAL / SUPPORTING SOURCE INVENTORY ONLY (2026-12-21).** This repository is the tenth supporting integration participant for offline data-lifecycle, migration, retention, deletion, recovery, privacy and resource-boundary conformance, alongside its historical source inventory. It does not own production runtime, storage, media processing, notification, realtime, hosting or VPS operations. The separately approved VPS role is limited to temporary video-feed metadata ingestion/staging in Testagram-backend, with a maximum four-hour TTL; Data Centre does not host or control that worker. The authoritative product runtime is `Trendyzima/blogger-and-GitHub-` (Main Worker/Pages/D1); public member media remains in each member's own Blogger blog. Preserve this repository's historical designs and source for audit/reuse only. Do not provision VPS/VMs, node agents, Compose stacks, HLS services, independent databases, media origins or production routes from these files. GitHub Actions is the automation/orchestration plane, not a persistent runtime. Google AI, where approved, is integrated through Main's secured server-side adapter.

# Testagram Data Centre — historical source archive

This repository preserves historical infrastructure, storage, media-processing, notification, realtime, node-agent and operations experiments for audit and controlled component extraction. **It is not an active Testagram production data centre or runtime.**

## Current platform ownership

- **Main application and only production runtime:** [Trendyzima/blogger-and-GitHub-](https://github.com/Trendyzima/blogger-and-GitHub-) owns the webapp, Worker/Pages/D1, identity, authorization, social graph, publishing, feeds, media metadata, notifications, commerce, federation routes and deployment.
- **Canonical public media:** each member's own connected Blogger blog. Main verifies ownership and stores lifecycle/reference metadata; this repository must not store, copy, transform or re-host public media binaries.
- **API contracts:** [Trendyzima/testagram-api](https://github.com/Trendyzima/testagram-api), build-time contracts only.
- **Android client:** [Trendyzima/testagram-flutter-client-](https://github.com/Trendyzima/testagram-flutter-client-), which calls Main.
- **Automation and ranking evaluation:** [Trendyzima/actions-rank](https://github.com/Trendyzima/actions-rank), using GitHub Actions only.\n- **Data lifecycle and resilience conformance:** this repository supplies migration, retention, deletion, recovery, privacy and resource-boundary fixtures; Main remains the only runtime and data authority.
- **Federation and media compatibility:** [Trendyzima/federation](https://github.com/Trendyzima/federation) and [Trendyzima/cdn-](https://github.com/Trendyzima/cdn-), protocol/compatibility sources only.

## Explicitly not part of the product architecture

- General-purpose VPS/Instabox hosting, self-hosted production machines, persistent node agents or Docker Compose production stacks. The only exception is the separately owned, bounded temporary video-feed staging worker in Testagram-backend (metadata-only, maximum four-hour TTL, no durable media bytes).
- Independent PostgreSQL databases, MinIO/R2/B2 media origins, object-storage replicas or media control planes.
- HLS/DASH processing, independent video APIs, separate notification/realtime services or a second API gateway.
- A separate AI service or local inference server. Approved Google AI capabilities belong behind Main's secured server-side integration.

Legacy deployment and runtime-publication workflows are being disabled. Remaining CI jobs use temporary GitHub-hosted runners and disposable test fixtures only; those are not product servers.

## Safe preservation and extraction

Do not delete historical source, migration files or archive artifacts merely because the runtime is retired. Do not start a legacy stack, create infrastructure, provision a VPS, publish runtime images, or write to external storage providers for ordinary Testagram development.

An individual component may be extracted only after its owner, contract, privacy boundary, managed-service dependency, data migration and rollback plan are reviewed. Its destination must be one of the nine core repositories, and Main must remain its sole production runtime owner.

## Ten-repository integration

This repository is the tenth supporting integration participant alongside the nine core product repositories. It supplies offline conformance fixtures and historical source evidence through an immutable Actions Rank commit pin; the receiver writes only its own metadata acknowledgment. It does not become a tenth product runtime or a data-plane dependency.

- API registry: `Trendyzima/testagram-api` records the nine core product repositories separately from this supporting participant.
- CI enforcement: `Trendyzima/actions-rank` checks this repository at a full immutable commit SHA and rejects activation of historical independent databases, media origins, realtime services, FFmpeg/HLS workers, node agents or deployment stacks.
- Runtime extraction: compatible behavior must be re-specified in the API contracts and implemented by Main. Flutter consumes Main APIs; it never calls this repository directly.
- Evidence: the previous nine-of-nine controlled mesh receipt is historical. The expanded topology requires a fresh ten-of-ten event receipt before the mesh can be declared complete.

See [`docs/DATA_CENTRE_INTEGRATION.md`](docs/DATA_CENTRE_INTEGRATION.md) for the complete boundary and extraction policy.

## Historical documentation

The service catalogue, Compose files, VPS instructions, node-agent designs, HLS pipeline and storage-provider experiments below are retained as historical records. They are not operational instructions, approved deployment targets or evidence that any service is currently deployed or healthy.
