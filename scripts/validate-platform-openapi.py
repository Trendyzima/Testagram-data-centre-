#!/usr/bin/env python3
"""Validate Testagram internal and hosting OpenAPI contracts without network access."""
from pathlib import Path

try:
    import yaml
except ImportError as exc:
    raise SystemExit("PyYAML is required: python -m pip install PyYAML") from exc

contracts = [
    (
        Path("docs/platform/openapi/internal-platform.yaml"),
        "Testagram Internal Platform API",
        {
            "/healthz", "/readyz", "/metrics",
            "/v1/config/set",
            "/v1/config/{key}", "/v1/events", "/v1/audit",
        },
    ),
    (
        Path("docs/platform/openapi/hosting-control-plane.yaml"),
        "Testagram Hosting Control Plane API",
        {
            "/healthz", "/readyz", "/v1/hosting/health",
            "/v1/hosting/nodes", "/v1/hosting/usage",
            "/v1/hosting/domains", "/v1/hosting/domains/{slug}/activate",
            "/v1/hosting/domains/{slug}/disable", "/v1/hosting/tls/authorize", "/v1/hosting/dns/records",
            "/v1/hosting/deployments", "/v1/hosting/deployments/{id}",
            "/v1/hosting/backups", "/v1/hosting/backups/{id}/verify",
            "/v1/hosting/recovery/drills",
        },
    ),
    (
        Path("docs/platform/openapi/media-lifecycle-v1.yaml"),
        "Testagram Data Centre Media Lifecycle API",
        {
            "/internal/v1/media/readyz",
            "/internal/v1/media/upload-url",
            "/internal/v1/media/verify",
            "/internal/v1/media/status",
            "/internal/v1/media/download-url",
            "/internal/v1/media/delete",
        },
    ),
    (
        Path("docs/platform/openapi/identity-evidence-v1.yaml"),
        "Testagram Data Centre Identity Evidence API",
        {
            "/internal/v1/identity-evidence/readyz",
            "/internal/v1/identity-evidence/upload-url",
            "/internal/v1/identity-evidence/verify",
            "/internal/v1/identity-evidence/status",
            "/internal/v1/identity-evidence/download-url",
            "/internal/v1/identity-evidence/delete",
        },
    ),
]

for path, expected_title, required in contracts:
    doc = yaml.safe_load(path.read_text(encoding="utf-8"))
    assert doc.get("openapi", "").startswith("3.1."), f"{path}: OpenAPI 3.1 is required"
    assert doc.get("info", {}).get("title") == expected_title, f"{path}: unexpected title"
    paths = doc.get("paths", {})
    missing = sorted(required - set(paths))
    assert not missing, f"{path}: missing endpoints: {missing}"
    for route, operations in paths.items():
        assert isinstance(operations, dict) and operations, f"{path}: no operations for {route}"
        for method, operation in operations.items():
            assert method in {"get", "post", "put", "patch", "delete"}, f"{path}: invalid method {method} on {route}"
            assert isinstance(operation.get("responses"), dict) and operation["responses"], f"{path}: missing responses for {method.upper()} {route}"
            if route.startswith("/v1/") and route not in {"/v1/config/{key}", "/v1/hosting/tls/authorize"}:
                assert operation.get("security", doc.get("security")), f"{path}: internal route lacks declared auth: {method.upper()} {route}"
    print(f"OpenAPI structure validation passed: {path} ({len(paths)} paths)")

    if path.name == "internal-platform.yaml":
        versioned_routes = {"/v1/config/set", "/v1/events", "/v1/audit"}
        for route in versioned_routes:
            for method, operation in paths[route].items():
                version_parameter = next(
                    (parameter for parameter in operation.get("parameters", [])
                     if parameter.get("in") == "header" and parameter.get("name") == "X-Testagram-API-Version"),
                    None,
                )
                assert version_parameter and version_parameter.get("required") is True, (
                    f"{path}: {method.upper()} {route} must require X-Testagram-API-Version"
                )
                assert version_parameter.get("schema", {}).get("const") == "1", (
                    f"{path}: {method.upper()} {route} must pin API version 1"
                )
        platform_source = Path("backend/services/platform/main.go").read_text(encoding="utf-8")
        assert 'r.Header.Get("X-Testagram-API-Version") != "1"' in platform_source, (
            "Platform write handlers must reject missing or unsupported internal API versions"
        )
        platform_tests = Path("backend/services/platform/main_test.go").read_text(encoding="utf-8")
        assert "TestPlatformAuthorizationRequiresVersionOne" in platform_tests, (
            "Platform API version rejection needs a regression test"
        )

    if path.name == "identity-evidence-v1.yaml":
        for route, operations in paths.items():
            assert operations.get("security", doc.get("security")), f"{path}: identity route lacks dedicated service authentication: {route}"
        assert "IdentityEvidenceBearer" in doc.get("components", {}).get("securitySchemes", {}), f"{path}: dedicated identity evidence bearer scheme missing"
        assert "identity-evidence-private" in str(doc), f"{path}: isolated evidence namespace missing"

media_source = Path("backend/services/media/main.go").read_text(encoding="utf-8")
# gofmt runs earlier in this workflow and inserts spaces around Go call
# arguments. Compare normalized source so this contract check is formatting
# independent while still requiring the exact route-to-handler registration.
normalized_media_source = "".join(media_source.split())
identity_handlers = {
    "/internal/v1/identity-evidence/readyz": "s.identityReady",
    "/internal/v1/identity-evidence/upload-url": "s.uploadURL",
    "/internal/v1/identity-evidence/verify": "s.verify",
    "/internal/v1/identity-evidence/status": "s.status",
    "/internal/v1/identity-evidence/download-url": "s.downloadURL",
    "/internal/v1/identity-evidence/delete": "s.delete",
}
for route, handler in identity_handlers.items():
    expected_registration = f'mux.HandleFunc("{route}",{handler})'
    if expected_registration not in normalized_media_source:
        raise AssertionError(f"identity-evidence OpenAPI route is not registered by its provider: {route}")
media_source = Path("backend/services/media/main.go").read_text(encoding="utf-8")
normalized_media_source = "".join(media_source.split())
media_handlers = {
    "/internal/v1/media/readyz": "s.mediaReady",
    "/internal/v1/media/upload-url": "s.uploadURL",
    "/internal/v1/media/verify": "s.verify",
    "/internal/v1/media/status": "s.status",
    "/internal/v1/media/download-url": "s.downloadURL",
    "/internal/v1/media/delete": "s.delete",
}
for route, handler in media_handlers.items():
    expected_registration = f'mux.HandleFunc("{route}",{handler})'
    if expected_registration not in normalized_media_source:
        raise AssertionError(f"media lifecycle OpenAPI route is not registered by its provider: {route}")

identity_tests = Path("backend/services/media/main_test.go").read_text(encoding="utf-8")
for test in (
    "TestIdentityEvidenceNamespaceRequiresDedicatedRoute",
    "TestIdentityEvidenceReadinessRequiresDedicatedCredential",
    "TestIdentityEvidenceNamespaceIsPrivateAndBoundToApplication",
):
    if test not in identity_tests:
        raise AssertionError(f"identity-evidence security/integrity test missing: {test}")
