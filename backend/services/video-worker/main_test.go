package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckMediaRootAcceptsWritableDirectory(t *testing.T) {
	root := t.TempDir()
	if err := checkMediaRoot(root); err != nil {
		t.Fatalf("checkMediaRoot(%q): %v", root, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("healthcheck probe was not cleaned up: %v", entries)
	}
}

func TestCheckMediaRootRejectsMissingDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	if err := checkMediaRoot(root); err == nil {
		t.Fatal("expected missing media root to fail")
	}
}

func TestCheckMediaRootRejectsFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(root, []byte("probe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkMediaRoot(root); err == nil {
		t.Fatal("expected a file to fail media-root validation")
	}
}

func TestHealthcheckRequiresDatabaseURL(t *testing.T) {
	if err := healthcheck(context.Background(), "", t.TempDir()); err == nil {
		t.Fatal("expected empty DATABASE_URL to fail")
	}
}

func TestDurableGeneratedAssetGateAllowsImplementedGeneratedAssets(t *testing.T) {
	for _, kind := range []string{"poster", "transcode"} {
		if err := durableGeneratedAssetGate(true, kind); err != nil {
			t.Fatalf("durable %s job should be accepted after generated asset persistence: %v", kind, err)
		}
		if err := durableGeneratedAssetGate(false, kind); err != nil {
			t.Fatalf("legacy local %s job should remain available: %v", kind, err)
		}
	}
	if err := durableGeneratedAssetGate(true, "unexpected"); err == nil {
		t.Fatal("unknown durable video job must fail closed")
	}
}


func TestValidateGeneratedOutputRequiresCompleteHLSReferences(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "master.m3u8"), []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=500000\n240p.m3u8\n"), 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "240p.m3u8"), []byte("#EXTM3U\n#EXTINF:4.0,\n240p000.ts\n#EXT-X-ENDLIST\n"), 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "240p000.ts"), []byte("segment"), 0600); err != nil { t.Fatal(err) }
	if err := validateGeneratedOutput(root, "transcode"); err != nil { t.Fatalf("valid HLS output rejected: %v", err) }
	if err := os.Remove(filepath.Join(root, "240p000.ts")); err != nil { t.Fatal(err) }
	if err := validateGeneratedOutput(root, "transcode"); err == nil { t.Fatal("HLS output with missing segment was accepted") }
}

func TestValidateGeneratedOutputRejectsUnsafeHLSReferences(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "master.m3u8"), []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=500000\n../outside.m3u8\n"), 0600); err != nil { t.Fatal(err) }
	if err := validateGeneratedOutput(root, "transcode"); err == nil { t.Fatal("path traversal in HLS playlist was accepted") }
}

func TestValidateGeneratedOutputRequiresPoster(t *testing.T) {
	root := t.TempDir()
	if err := validateGeneratedOutput(root, "poster"); err == nil { t.Fatal("missing poster was accepted") }
	if err := os.WriteFile(filepath.Join(root, "poster.jpg"), []byte("jpeg"), 0600); err != nil { t.Fatal(err) }
	if err := validateGeneratedOutput(root, "poster"); err != nil { t.Fatalf("valid poster rejected: %v", err) }
}

func TestGeneratedAssetVisibilityNeverPublishesDuringProcessing(t *testing.T) {
	for _, requested := range []string{"private", "unlisted", "public", "unknown"} {
		_ = requested // visibility intent must not influence worker registration.
		if got := generatedAssetVisibility(); got != "private" {
			t.Fatalf("worker registration visibility = %q, want private", got)
		}
	}
}
