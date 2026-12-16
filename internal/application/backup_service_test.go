package application

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sigxcpu/nas/internal/adapters/outbound/backup"
	"github.com/sigxcpu/nas/internal/domain"
)

func TestBackupServiceCreatePlanAndApplyRestore(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	cronDir := filepath.Join(tmp, "cron")
	_ = os.MkdirAll(filepath.Join(cronDir, "nightly"), 0o755)
	jobData := []byte(`{"id":"nightly","schedule":"0 2 * * *","image":"alpine"}`)
	_ = os.WriteFile(filepath.Join(cronDir, "nightly", "job.json"), jobData, 0o600)

	store := backup.NewFileStore(filepath.Join(tmp, "backups"))
	svc := NewBackupService(store, backup.NewTarGzCodec(), backup.NewCronContributor(cronDir))

	created, err := svc.CreateBackup(ctx, "initial snapshot", nil, false, domain.BackupTriggerManual)
	if err != nil {
		t.Fatalf("CreateBackup failed: %v", err)
	}
	if created.SizeBytes == 0 || created.SHA256 == "" {
		t.Fatalf("expected non-empty size and sha256, got %+v", created)
	}

	// Mutate host descriptor so PlanRestore sees UPDATE.
	_ = os.WriteFile(filepath.Join(cronDir, "nightly", "job.json"), []byte(`{"id":"nightly","schedule":"0 4 * * *"}`), 0o600)

	plan, err := svc.PlanRestore(ctx, created.ID, nil, nil)
	if err != nil {
		t.Fatalf("PlanRestore failed: %v", err)
	}
	if len(plan.Sections) != 1 || len(plan.Sections[0].Items) != 1 || plan.Sections[0].Items[0].Action != domain.RestoreActionUpdate {
		t.Fatalf("expected 1 UPDATE item in restore plan, got %+v", plan.Sections)
	}

	// ApplyRestore with safety backup enabled.
	res, err := svc.ApplyRestore(ctx, created.ID, nil, nil, true, true)
	if err != nil {
		t.Fatalf("ApplyRestore failed: %v", err)
	}
	if res.SafetyBackupID == "" {
		t.Fatal("expected pre-restore safety backup ID")
	}
	restored, err := os.ReadFile(filepath.Join(cronDir, "nightly", "job.json"))
	if err != nil || string(restored) != string(jobData) {
		t.Fatalf("expected restored job.json to match original, got %q (err=%v)", restored, err)
	}

	// Schedule update validates cron expression.
	if _, err := svc.UpdateSchedule(ctx, domain.BackupSchedule{Enabled: true, Schedule: "not-a-cron"}); err == nil {
		t.Fatal("expected error for invalid cron schedule")
	}
	sched, err := svc.UpdateSchedule(ctx, domain.BackupSchedule{Enabled: true, Schedule: "0 3 * * *", KeepLast: 7})
	if err != nil || !sched.Enabled || sched.KeepLast != 7 {
		t.Fatalf("UpdateSchedule failed: %+v err=%v", sched, err)
	}
}
