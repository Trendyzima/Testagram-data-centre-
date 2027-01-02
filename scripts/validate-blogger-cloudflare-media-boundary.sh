#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
grep -Fq "HISTORICAL / SUPERSEDED FOR TESTAGRAM PRODUCTION" docs/fresh-platform-storage-contract.md
grep -Fq "Blogger binaries, Cloudflare metadata" docs/BLOGGER_CLOUDFLARE_MEDIA_BOUNDARY.md
grep -Fq "Each creator's own connected Blogger blog stores the actual public image and video binaries." docs/BLOGGER_CLOUDFLARE_MEDIA_BOUNDARY.md
grep -Fq "Cloudflare D1 stores metadata and references only" docs/BLOGGER_CLOUDFLARE_MEDIA_BOUNDARY.md
grep -Fq "must not relay, transform, persist or cache playback bytes" docs/BLOGGER_CLOUDFLARE_MEDIA_BOUNDARY.md
grep -Fq "auxiliary conformance support outside the ten authoritative repositories" docs/BLOGGER_CLOUDFLARE_MEDIA_BOUNDARY.md
echo "Data Centre Blogger-binary / Cloudflare-metadata conformance: PASS"
