> **ARCHIVED / NOT A TESTAGRAM PRODUCTION SERVICE.** This standalone component is preserved for forensic comparison only. It is not an approved runtime, database, identity authority, notification service, compute scheduler, storage node or deployment target. Do not start, deploy, enroll or wire it into production. Main/Cloudflare owns product state, identity, authorization, notifications, configuration and deployment. The only permitted VPS workload is the separate metadata-only Blogger feed ingestion worker in `Trendyzima/Testagram-backend-`, with a maximum four-hour scratch TTL and no video-byte storage, processing or serving.

The former PostgreSQL-backed notification API, session checks and event stream are not a production notification path. Use Main's existing D1-backed notification APIs and authorization.

# Notification service

Private Testagram notification API and streaming service.

Authenticated user routes accept only short-lived Testagram-native HS256 access
tokens issued by the Backend. The service verifies the signature, fixed issuer
and audience, role, UUID subject/session, token lifetime and token version, then
checks the live PostgreSQL session, revocation state, account status, verified
email and approved-registration state before resolving the canonical Testagram
UUID. It shares the exact `TESTAGRAM_AUTH_JWT_SECRET` with Backend; there is no
external identity provider, third-party JWT, or cross-provider fallback.

Internal producer routes require the separate `NOTIFICATION_INTERNAL_TOKEN`.
Never ship that token or the native signing secret to Flutter or browsers.
