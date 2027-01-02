> **ARCHITECTURE STATUS — GREENFIELD SUPPORTING CONFORMANCE ORGAN (2026-12-26).** This repository is auxiliary conformance support outside the ten authoritative Blueski/Testagram organs. It owns offline data-lifecycle, retention, expiry, deletion, recovery, privacy and resource-boundary conformance. It does not own a product runtime, identity authority, database, durable media origin, hosting or VPS operations. The separately approved VPS role remains limited to temporary video-feed metadata ingestion/staging in `Trendyzima/Testagram-backend-`, with a maximum four-hour TTL; Data Centre does not host or control that worker. Main (`Trendyzima/blogger-and-GitHub-`) is the sole product runtime and Cloudflare/D1 authority; each member's own Blogger blog remains the durable media origin. This is a new platform: historical experiments in this repository are inert audit material, not source systems to copy, import, or deploy. Do not provision VPS/VMs, node agents, Compose stacks, HLS services, independent databases, media origins or production routes from archived files. GitHub Actions is the automation/conformance plane, not a persistent runtime. Google AI, where approved, is integrated through Main's secured server-side adapter.

# Blueski/Testagram Data Centre — auxiliary conformance support (outside the ten)

This repository supplies offline conformance fixtures and architecture-boundary checks for the new ten-organ platform, but is not one of its ten authoritative organs. Historical infrastructure, storage, media-processing, notification, realtime, node-agent and operations experiments remain inert audit artifacts; they are not runtime dependencies or components to transplant into the new platform.

## Current platform ownership

- **Main application and only production runtime:** [Trendyzima/blogger-and-GitHub-](https://github.com/Trendyzima/blogger-and-GitHub-) owns the webapp, Worker/Pages/D1, identity, authorization, social graph, publishing, feeds, media metadata, notifications, commerce, federation routes and deployment.
- **Canonical public media:** each member's own connected Blogger blog. Main verifies ownership and stores lifecycle/reference metadata; this repository must not store, copy, transform or re-host public media binaries.
- **API contracts:** [Trendyzima/testagram-api](https://github.com/Trendyzima/testagram-api), build-time contracts only.
- **Android client:** [Trendyzima/testagram-flutter-client-](https://github.com/Trendyzima/testagram-flutter-client-), which calls Main.
- **Automation and ranking evaluation:** [Trendyzima/actions-rank](https://github.com/Trendyzima/actions-rank), using GitHub Actions only.
- **Data lifecycle and resilience conformance:** this repository supplies retention, expiry, deletion, recovery, privacy and resource-boundary fixtures; Main remains the only runtime and data authority.
- **Federation and media compatibility:** [Trendyzima/federation](https://github.com/Trendyzima/federation) and [Trendyzima/cdn-](https://github.com/Trendyzima/cdn-), protocol/compatibility sources only.

## Explicitly not part of the product architecture

- General-purpose VPS/Instabox hosting, self-hosted production machines, persistent node agents or Docker Compose production stacks. The only exception is the separately owned, bounded temporary video-feed staging worker in Testagram-backend (metadata-only, maximum four-hour TTL, no durable media bytes).
- Independent PostgreSQL databases, MinIO/R2/B2 media origins, object-storage replicas or media control planes.
- HLS/DASH processing, independent video APIs, separate notification/realtime services or a second API gateway.
- A separate AI service or local inference server. Approved Google AI capabilities belong behind Main's secured server-side integration.

Legacy deployment and runtime-publication workflows are being disabled. Remaining CI jobs use temporary GitHub-hosted runners and disposable test fixtures only; those are not product servers.

## Safe preservation and extraction

Preserve historical source and archive artifacts as audit evidence, but do not treat them as implementation inputs for the greenfield platform. Do not start archived stacks, create infrastructure, provision additional VPS services, publish legacy runtime images, or write to external storage providers for ordinary platform development.

Do not transplant historical services or databases into the new platform. Implement new capabilities in their designated owning organ against the current API contracts. Any exception requires an explicit architecture decision; Main remains the sole product runtime owner.

## Auxiliary conformance integration (not a mesh organ)

This repository is not one of the ten integrated organs. It is auxiliary, read-only conformance support outside the authoritative ten. Actions Rank may check its lifecycle and resource-boundary fixtures at an immutable commit, but it has no mesh receiver, does not publish mesh events, does not write acknowledgments, and does not count toward ten-node acceptance.

- API registry: `Trendyzima/testagram-api` records the exact ten authoritative repositories and separately lists this repository as auxiliary conformance support.
- CI enforcement: `Trendyzima/actions-rank` checks this repository at a full immutable commit SHA and rejects activation of historical independent databases, media origins, realtime services, FFmpeg/HLS workers, node agents or deployment stacks.
- Runtime extraction: compatible behavior must be re-specified in the API contracts and implemented by Main. Flutter consumes Main APIs; it never calls this repository directly.
- Evidence: this repository's auxiliary conformance checks are separate from ten-of-ten mesh receipts and do not prove production event transport or live product operation.

See [`docs/DATA_CENTRE_INTEGRATION.md`](docs/DATA_CENTRE_INTEGRATION.md) for the complete boundary and extraction policy.

## Historical documentation

The service catalogue, Compose files, VPS instructions, node-agent designs, HLS pipeline and storage-provider experiments below are retained as historical records. They are not operational instructions, approved deployment targets or evidence that any service is currently deployed or healthy.
