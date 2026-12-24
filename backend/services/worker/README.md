> **ARCHIVED / NOT A TESTAGRAM PRODUCTION SERVICE.** This standalone component is preserved for forensic comparison only. It is not an approved runtime, database, identity authority, notification service, compute scheduler, storage node or deployment target. Do not start, deploy, enroll or wire it into production. Main/Cloudflare owns product state, identity, authorization, notifications, configuration and deployment. The only permitted VPS workload is the separate metadata-only Blogger feed ingestion worker in `Trendyzima/Testagram-backend-`, with a maximum four-hour scratch TTL and no video-byte storage, processing or serving.

# Legacy Data Centre maintenance worker

This Go worker belongs to the retired VPS node-control-plane architecture. It connects to the historical PostgreSQL `vps_nodes` and `vps_workloads` tables, marks stale nodes offline and requeues workloads. It is not the approved temporary Blogger video-feed metadata worker.

Do not build, deploy, schedule or connect this worker to Testagram production. The approved optional VPS lane is isolated to `Trendyzima/Testagram-backend-/cmd/video-feed-ingest`, which fetches only fixed public Blogger Atom metadata, stores a bounded manifest for at most four hours, and deletes it after Main's D1 acknowledgment. It never schedules remote compute or storage nodes.

The source and tests remain available for forensic review only.
