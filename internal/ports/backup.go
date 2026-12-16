package ports

import (
	"context"

	"github.com/sigxcpu/nas/internal/domain"
)

// BackupContributor is implemented by each subsystem that owns descriptors or
// configuration files (config, docker, kvm, lxc, shares, cron, preferences, zfs).
type BackupContributor interface {
	Section() string
	Export(ctx context.Context, opts domain.ExportOptions) ([]domain.BackupEntry, error)
	PlanRestore(ctx context.Context, entries []domain.BackupEntry) (*domain.SectionDiff, error)
	ApplyRestore(ctx context.Context, entries []domain.BackupEntry, opts domain.RestoreOptions) error
}

// BackupCodec encodes and decodes config backup bundles.
type BackupCodec interface {
	Encode(manifest domain.BackupManifest, entries []domain.BackupEntry) ([]byte, domain.BackupManifest, error)
	Decode(raw []byte) (*domain.BackupManifest, []domain.BackupEntry, error)
}

// BackupStore persists config backup bundles, metadata, and schedule state on disk.
type BackupStore interface {
	ListBackups(ctx context.Context) ([]domain.ConfigBackup, error)
	GetBackup(ctx context.Context, id string) (*domain.ConfigBackup, error)
	SaveBackup(ctx context.Context, meta domain.ConfigBackup, raw []byte) (*domain.ConfigBackup, error)
	ReadBackup(ctx context.Context, id string) (*domain.ConfigBackup, []byte, error)
	DeleteBackup(ctx context.Context, id string) error
	PruneBackups(ctx context.Context, trigger string, keepLast int) (int, error)

	GetSchedule(ctx context.Context) (*domain.BackupSchedule, error)
	SaveSchedule(ctx context.Context, sched domain.BackupSchedule) (*domain.BackupSchedule, error)
}
