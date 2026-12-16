package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigxcpu/nas/internal/domain"
)

func TestEncodeDecodeBundleRoundTrip(t *testing.T) {
	entries := []domain.BackupEntry{
		{Section: domain.BackupSectionConfig, Path: "config.yaml", Data: []byte("server:\n  http_port: 8080\n"), Mode: 0o600},
		{Section: domain.BackupSectionDocker, Path: "nginx/compose.yaml", Data: []byte("services:\n  web:\n    image: nginx\n"), Mode: 0o644},
	}
	manifest := domain.BackupManifest{
		NaNVersion: "v1.6.12",
		Hostname:   "nas-test",
		Trigger:    domain.BackupTriggerManual,
	}

	raw, encodedManifest, err := EncodeBundle(manifest, entries)
	if err != nil {
		t.Fatalf("EncodeBundle failed: %v", err)
	}
	if len(encodedManifest.Checksums) != 2 {
		t.Fatalf("expected 2 checksums, got %d", len(encodedManifest.Checksums))
	}

	decodedManifest, decodedEntries, err := DecodeBundle(raw)
	if err != nil {
		t.Fatalf("DecodeBundle failed: %v", err)
	}
	if decodedManifest.Hostname != "nas-test" || len(decodedEntries) != 2 {
		t.Fatalf("unexpected decoded manifest/entries: %+v, len=%d", decodedManifest, len(decodedEntries))
	}
	if string(decodedEntries[1].Data) != string(entries[1].Data) {
		t.Fatalf("data mismatch: got %q, want %q", decodedEntries[1].Data, entries[1].Data)
	}
}

func TestDecodeBundleRejectsPathTraversal(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = writeTarFile(tw, "../evil.txt", []byte("nope"), 0o600, time.Now())
	_ = tw.Close()
	_ = gz.Close()

	if _, _, err := DecodeBundle(buf.Bytes()); err == nil {
		t.Fatal("expected error for path traversal archive entry, got nil")
	}
}

func TestFileStoreCRUDAndPrune(t *testing.T) {
	ctx := context.Background()
	store := NewFileStore(t.TempDir())

	t0 := time.Now().UTC().Add(-3 * time.Hour)
	for i, id := range []string{"sched-1", "sched-2", "sched-3"} {
		_, err := store.SaveBackup(ctx, domain.ConfigBackup{
			ID:         id,
			Trigger:    domain.BackupTriggerScheduled,
			CreateTime: t0.Add(time.Duration(i) * time.Hour),
		}, []byte("bundle-"+id))
		if err != nil {
			t.Fatalf("SaveBackup %s failed: %v", id, err)
		}
	}

	list, err := store.ListBackups(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListBackups got %d err=%v", len(list), err)
	}
	if list[0].ID != "sched-3" {
		t.Fatalf("expected newest first (sched-3), got %s", list[0].ID)
	}

	pruned, err := store.PruneBackups(ctx, domain.BackupTriggerScheduled, 2)
	if err != nil || pruned != 1 {
		t.Fatalf("PruneBackups got pruned=%d err=%v", pruned, err)
	}
	if _, err := store.GetBackup(ctx, "sched-1"); err == nil {
		t.Fatal("expected oldest backup sched-1 to be pruned")
	}
}

func TestContributorsExportPlanAndApply(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Config contributor redacts jwt_secret when IncludeSecrets=false
	cfgPath := filepath.Join(tmp, "config.yaml")
	_ = os.WriteFile(cfgPath, []byte("server:\n  http_port: 8080\n  jwt_secret: supersecret\n"), 0o600)
	cfgContrib := NewConfigContributor(cfgPath)

	entries, err := cfgContrib.Export(ctx, domain.ExportOptions{IncludeSecrets: false})
	if err != nil || len(entries) != 1 {
		t.Fatalf("ConfigContributor.Export failed: len=%d err=%v", len(entries), err)
	}
	if strings.Contains(string(entries[0].Data), "supersecret") {
		t.Fatalf("expected jwt_secret to be redacted, got:\n%s", entries[0].Data)
	}

	// 2. Docker contributor exports compose.yaml (not .env when IncludeSecrets=false) and warns on missing bind path
	dockerDir := filepath.Join(tmp, "docker")
	appDir := filepath.Join(dockerDir, "nextcloud")
	_ = os.MkdirAll(appDir, 0o755)
	composeYAML := "services:\n  app:\n    image: nextcloud\n    volumes:\n      - /nonexistent/nan-test-path:/var/www/html\n"
	_ = os.WriteFile(filepath.Join(appDir, "compose.yaml"), []byte(composeYAML), 0o644)
	_ = os.WriteFile(filepath.Join(appDir, ".env"), []byte("DB_PASS=secret\n"), 0o600)

	dockerContrib := NewDockerContributor(dockerDir)
	dockerEntries, err := dockerContrib.Export(ctx, domain.ExportOptions{IncludeSecrets: false})
	if err != nil || len(dockerEntries) != 1 || dockerEntries[0].Path != "nextcloud/compose.yaml" {
		t.Fatalf("unexpected docker entries without secrets: %+v err=%v", dockerEntries, err)
	}

	diff, err := dockerContrib.PlanRestore(ctx, dockerEntries)
	if err != nil {
		t.Fatalf("PlanRestore failed: %v", err)
	}
	if len(diff.Items) != 1 || diff.Items[0].Action != domain.RestoreActionUnchanged {
		t.Fatalf("expected UNCHANGED item, got %+v", diff.Items)
	}
	if len(diff.Warnings) == 0 || !strings.Contains(diff.Warnings[0], "/nonexistent/nan-test-path") {
		t.Fatalf("expected missing host path warning, got %+v", diff.Warnings)
	}

	// 3. ApplyRestore into a fresh directory creates the compose file
	freshDockerDir := filepath.Join(tmp, "docker-restored")
	freshContrib := NewDockerContributor(freshDockerDir)
	if err := freshContrib.ApplyRestore(ctx, dockerEntries, domain.RestoreOptions{OverwriteExisting: true}); err != nil {
		t.Fatalf("ApplyRestore failed: %v", err)
	}
	restored, err := os.ReadFile(filepath.Join(freshDockerDir, "nextcloud", "compose.yaml"))
	if err != nil || string(restored) != composeYAML {
		t.Fatalf("restored compose mismatch: err=%v data=%q", err, restored)
	}
}
