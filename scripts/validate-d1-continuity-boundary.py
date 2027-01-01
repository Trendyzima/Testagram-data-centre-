#!/usr/bin/env python3
"""Read-only conformance check for Main/D1, the bounded VPS journal and Data Centre's supporting role."""
from pathlib import Path
import json
import os
import re
import sys


def fail(message: str) -> None:
    print("FAIL: " + message, file=sys.stderr)
    raise SystemExit(1)


def read(root: Path, relative: str) -> str:
    path = root / relative
    if not path.is_file():
        fail("required source file is missing: " + str(path))
    return path.read_text(encoding="utf-8")


def yaml_child_block(text: str, parent: str, child: str) -> str:
    lines = text.splitlines()
    parent_index = next((i for i, line in enumerate(lines) if line == f"{parent}:"), None)
    if parent_index is None:
        fail(f"Compose file is missing top-level {parent}: section")
    child_index = next((i for i in range(parent_index + 1, len(lines)) if lines[i] == f"  {child}:"), None)
    if child_index is None:
        fail(f"Compose {parent}: section is missing {child}:")
    end = len(lines)
    for i in range(child_index + 1, len(lines)):
        if re.match(r"^  [A-Za-z0-9_.-]+:\s*$", lines[i]) or (lines[i] and not lines[i].startswith(" ")):
            end = i
            break
    return "\n".join(lines[child_index:end])


main = Path(os.environ.get("MAIN_SOURCE_ROOT", "testagram-source")).resolve()
backend = Path(os.environ.get("BACKEND_SOURCE_ROOT", "backend-source")).resolve()
api = Path(os.environ.get("API_CONTRACT_ROOT", "api-contracts")).resolve()
data_centre = Path(__file__).resolve().parents[1]

worker = read(main, "worker/index.ts")
outbox = read(main, "worker/service-event-outbox.ts")
migration = read(main, "worker/migrations/20261231_platform_service_event_outbox.sql")
journal = read(backend, "cmd/d1-journal/main.go")
journal_readme = read(backend, "cmd/d1-journal/README.md")
continuity_doc = read(backend, "deploy/d1-continuity.md")
compose = read(backend, "docker-compose.yml")
journal_service = yaml_child_block(compose, "services", "d1-journal")
gateway_service = yaml_child_block(compose, "services", "video-feed-ingest")
video_service = yaml_child_block(compose, "services", "video-feed-ingest-app")
tunnel_service = yaml_child_block(compose, "services", "cloudflared")
private_network = yaml_child_block(compose, "networks", "d1-journal-private")
quota_policy = read(backend, "internal/quota/policy.go")
api_schema = json.loads(read(api, "contracts/events/platform-service-webhook-v1.schema.json"))
journal_contract = read(api, "contracts/internal/openapi/d1-journal-v1.yaml")
for token in ("reaction.set.v1", "blogger.blogs.reconcile.v1", "blogger.blog.sync.v1",
              "encrypted_refresh_token", "CF-Access-Client-Id", "CF-Access-Client-Secret",
              "X-Testagram-Nonce", "/v1/continuity/public-snapshots/put",
              "/v1/continuity/public-snapshots/get", "/v1/continuity/quota-signal"):
    if token not in journal_contract:
        fail("canonical D1 journal contract is missing: " + token)
if ("X-Testagram-Signature" not in journal_contract or
    "HMAC-SHA256" not in journal_contract or
    "TestagramSignature" not in journal_contract):
    fail("canonical D1 journal contract must require HMAC-SHA256 request signatures")
main_journal = read(main, "worker/d1-journal.ts")
for token in ("blogger.blog.sync.v1", "encrypted_refresh_token", "CF-Access-Client-Id",
              "CF-Access-Client-Secret", "X-Testagram-Nonce", "X-Testagram-Signature",
              "D1_JOURNAL_HMAC_KEY", 'crypto.subtle.sign("HMAC"', "BLUESKI_ACTIONS_WEBHOOK_TOKEN"):
    if token not in main_journal:
        fail("Main D1 continuity implementation is missing: " + token)
dc_readme = read(data_centre, "README.md")
dc_boundary = read(data_centre, "docs/DATA_CENTRE_INTEGRATION.md")

# Main is the only product authority. The outbox is durable in D1 and event
# admission is paired with the relevant D1 mutation, not a queue-only write.
for token in (
    "admitServiceEvent", "dispatchServiceEventOutbox", "hasConfiguredServiceEventConsumer", "blogger.post.published", "blogger.blogs.reconcile.applied",
    "X-Testagram-Event-Digest", "X-Testagram-Signature", "X-Testagram-Ack-Signature",
    "active_key_id", "lease_generation", "MAX_ATTEMPTS", "Retry-After",
    "serviceEventOutboxMetrics", "acknowledgment_failures", "purgeAcknowledgedServiceEvents",
    "correlation_id: string", "event.version !== 1", "CORRELATION.test(event.correlation_id)", "const ID = /^evt_[a-f0-9]{32}$/", "now - 30 * 86400", "terminal_at<=?", "Number.isFinite(dateMs)",
    "const EVENT_TYPES = new Set", "function validEventData", "!EVENT_TYPES.has(event.type)",
):
    if token not in outbox and token not in worker:
        fail("Main outbox invariant missing: " + token)
for token in (
    "CREATE TABLE IF NOT EXISTS platform_service_events",
    "CREATE TABLE IF NOT EXISTS platform_service_event_deliveries", "terminal_at INTEGER",
    "idx_platform_service_event_delivery_due",
    "idx_platform_service_event_delivery_lease",
):
    if token not in migration:
        fail("D1 outbox migration invariant missing: " + token)
if "dispatchServiceEventOutbox(e.DB,e)" not in worker:
    fail("Main scheduled Worker does not dispatch the bounded outbox")

# The journal is reachable only through the private continuity gateway.
if "internal: true" not in private_network:
    fail("D1 journal Docker network must be internal-only")
if "D1_JOURNAL_ALLOW_PRIVATE_NETWORK_BIND" not in journal_service or "true" not in journal_service:
    fail("D1 journal private bind must require explicit Compose opt-in")
if "d1-journal-private" not in journal_service or "default" in journal_service or "ports:" in journal_service:
    fail("D1 journal must be private-network-only with no published host port")
if "d1-journal-private" not in gateway_service or "default" not in gateway_service or '"127.0.0.1:8788:8788"' not in gateway_service or 'D1_JOURNAL_UPSTREAM: "http://d1-journal:8791"' not in gateway_service or 'VIDEO_INGEST_UPSTREAM: "http://video-feed-ingest-app:8789"' not in gateway_service:
    fail("continuity gateway must be the only bridge between default and private journal networks")
if "d1-journal-private" in video_service or "d1-journal-private" in tunnel_service:
    fail("video worker and tunnel must not join the private journal network")
if "/data/blueski-d1-journal" not in journal_service or "/var/lib/blueski-d1-journal" not in journal_service:
    fail("D1 journal must use its dedicated persistent state volume")

# The VPS journal accepts only explicit operation-specific commands. It must
# never become a D1 client, SQL mirror, identity or payment authority.
for token in ('case "reaction.set.v1":', 'case "blogger.blogs.reconcile.v1":', 'case "blogger.blog.sync.v1":',
              "encrypted_refresh_token", "CF-Access-Client-Id", "CF-Access-Client-Secret",
              "X-Testagram-Timestamp", "X-Testagram-Nonce", "X-Testagram-Signature",
              "D1_JOURNAL_HMAC_KEY", "hmac.New(sha256.New",
              "maxCommands      = 1000", "maxStateBytes    = 16 << 20",
              "maxBodyBytes     = 64 * 1024", "maxNonces        = 2000",
              "leaseDuration    = 2 * time.Minute", "commandRetention = 7 * 24 * time.Hour",
              "nonceRetention   = 10 * time.Minute", "func pruneState", "func (s *journalStore) submit",
              "/v1/continuity/public-snapshots/put", "/v1/continuity/public-snapshots/get",
              "/v1/continuity/quota-signal"):
    if token not in journal:
        fail("bounded VPS journal invariant missing: " + token)
for token in ("if n.ExpiresAt > nonceCutoff", 'c.Status == "applied" || c.Status == "rejected"', "c.UpdatedAt < commandCutoff", "never silently drops accepted pending commands"):
    if token not in journal and token not in journal_readme:
        fail("journal retention invariant missing: " + token)

for forbidden in ('database/sql', 'D1Database', 'wrangler d1', "DATABASE_URL"):
    if forbidden in journal:
        fail("VPS journal contains prohibited D1/SQL authority marker: " + forbidden)
for token in ("reaction.set.v1", "blogger.blogs.reconcile.v1", "blogger.blog.sync.v1",
              "Main-encrypted refresh-token ciphertext", "Cloudflare Access service-token pair",
              "D1_JOURNAL_HMAC_KEY", "HMAC-SHA256", "public-only", "not a product API",
              "never connects to D1", "never executes SQL"):
    if token not in journal_readme:
        fail("journal operation boundary documentation missing: " + token)
if "all other write operations remain fail-closed" not in continuity_doc.lower():
    fail("unapproved write operations are not explicitly fail-closed")
for token in ("D1_JOURNAL_HMAC_KEY", "VIDEO_INGEST_HMAC_KEY", "HMAC-SHA256"):
    if token not in continuity_doc:
        fail("Backend continuity documentation is missing scoped signed-authentication configuration: " + token)
if "CLOUDFLARE_TUNNEL_TOKEN" in continuity_doc:
    fail("Backend continuity documentation still references the retired tunnel token.")

# Quota failback requires fresh exact evidence, a new provider window, healthy
# probes and completed reconciliation; clock-based failback is prohibited.
for token in ("func CanFailback", "healthyProbeCount < 3", "reconciliationComplete",
              "current.WindowStart.After(previousWindowStart)", "assessment.State != QuotaPrimary"):
    if token not in quota_policy:
        fail("quota failback conformance invariant missing: " + token)

# The shared API contract must describe the lifecycle signals without carrying
# user identifiers, OAuth grants, content or media bytes.
event_types = set(api_schema.get("properties", {}).get("type", {}).get("enum", []))
required_events = {
    "blogger.post.published",
    "blogger.blogs.reconcile.applied",
    "continuity.d1.quota.observed",
    "continuity.vps.job.accepted",
    "continuity.vps.job.acknowledged",
    "continuity.vps.job.expired",
    "continuity.replay.completed",
    "continuity.failback.verified",
}
missing = sorted(required_events - event_types)
if missing:
    fail("API lifecycle event schema is missing: " + ", ".join(missing))
event_start = outbox.find("const EVENT_TYPES = new Set([")
event_end = outbox.find("]);", event_start)
if event_start < 0 or event_end < 0:
    fail("Main outbox event type allowlist is missing")
local_event_types = set(re.findall(r'"([^"]+)"', outbox[event_start:event_end]))
if local_event_types != event_types:
    fail("Main outbox event type allowlist differs from the canonical API schema")
data_start = outbox.find("function validEventData(")
data_end = outbox.find("\n}\n", data_start)
if data_start < 0 or data_end < 0:
    fail("Main outbox metadata validator is missing")
local_data_keys = set(re.findall(r'case "([^"]+)":', outbox[data_start:data_end]))
api_data_keys = set(api_schema.get("properties", {}).get("data", {}).get("properties", {}).keys())
if local_data_keys != api_data_keys:
    fail("Main outbox metadata allowlist differs from the canonical API schema")

# Data Centre is a supporting-only conformance organ, never a second runtime.
for token in ("supporting conformance organ", "does not own a product runtime",
              "Main remains the sole product runtime"):
    if token.lower() not in dc_readme.lower() and token.lower() not in dc_boundary.lower():
        fail("Data Centre supporting-only boundary missing: " + token)
for forbidden in ("production deployment target", "database authority", "durable media origin"):
    if forbidden not in dc_boundary:
        fail("Data Centre must explicitly disclaim: " + forbidden)

print("PASS: Main D1 event outbox, three operation-scoped VPS journal commands, private gateway-only Docker network, dual-layer HMAC and Access authentication, quota failback proof, API lifecycle events and Data Centre supporting-only boundaries conform.")
