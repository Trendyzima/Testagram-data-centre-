# Blogger binaries, Cloudflare metadata — Data Centre conformance boundary

**Repository role:** tenth integrated supporting repository. This repository supplies historical source inventory and offline lifecycle, retention, deletion, recovery, privacy and resource-boundary conformance. It is not a production runtime.

## Current approved media authority

- Each creator's own connected Blogger blog stores the actual public image and video binaries.
- Cloudflare D1 stores metadata and references only: owner, blog, Blogger post/media IDs, verified URL, MIME type, byte count, dimensions, duration, content hash, visibility, verification and lifecycle state.
- The Main repository `Trendyzima/blogger-and-GitHub-` owns authorization, metadata writes, publishing, feeds and production deployment.
- Clients load the media directly from the verified Blogger origin. The Worker may issue a no-store redirect/reference but must not relay, transform or cache media bytes.
- This repository must not provide a competing media origin, database, public API, HLS/transcoding service, or permanent media replica.
- The historical B2/R2/MinIO/VPS media system remains preserved for audit, but is not an active Testagram product dependency.

## Conformance

Run `scripts/validate-blogger-cloudflare-media-boundary.sh`. It verifies that the historical storage document is explicitly marked superseded and that the current ownership contract is present. It does not run, deploy or mutate the historical infrastructure.
