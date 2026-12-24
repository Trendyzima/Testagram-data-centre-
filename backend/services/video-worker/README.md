> **ARCHIVED / NOT A TESTAGRAM PRODUCTION SERVICE.** This standalone service is preserved for forensic reference only. It is outside the approved Blogger + Cloudflare architecture and must not be deployed, started, or wired into production. Testagram's only VPS allowance is the separate metadata-only Blogger video-feed ingestion worker in `Trendyzima/Testagram-backend-`, with a maximum four-hour scratch TTL; it does not process, transcode, store or serve video bytes. Main/Cloudflare remains the only product runtime and Blogger remains the durable member-owned media origin.

# Testagram video worker

Consumes durable PostgreSQL jobs and runs local FFmpeg processing. Jobs are leased and retried; a failed transcode is marked failed after three attempts.

The worker writes only to Testagram-owned media storage. No managed video/CDN service is required.
