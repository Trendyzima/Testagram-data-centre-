> **ARCHIVED / NOT A TESTAGRAM PRODUCTION SERVICE.** This standalone component is preserved for forensic comparison only. It is not an approved runtime, database, identity authority, notification service, compute scheduler, storage node or deployment target. Do not start, deploy, enroll or wire it into production. Main/Cloudflare owns product state, identity, authorization, notifications, configuration and deployment. The only permitted VPS workload is the separate metadata-only Blogger feed ingestion worker in `Trendyzima/Testagram-backend-`, with a maximum four-hour scratch TTL and no video-byte storage, processing or serving.

# Legacy Data Centre node control plane

This Go service is part of the retired distributed VPS/node architecture. It registers nodes, issues node tokens, reports CPU/RAM/storage capacity, allocates workloads and manages remote compute/storage resources through PostgreSQL-backed control-plane state.

It is not part of the approved Testagram production architecture. Do not deploy it, create node credentials, enroll Android/Linux nodes, schedule workloads or use it to provision storage replicas. Main/Cloudflare remains the only product runtime. The only VPS allowance is the separate metadata-only Blogger feed worker in `Testagram-backend-/cmd/video-feed-ingest`.

The source and tests remain available for forensic review only.
