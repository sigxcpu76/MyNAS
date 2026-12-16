package domain

import "time"

const (
	BackupSchemaVersion = 1

	BackupSectionConfig       = "config"
	BackupSectionDocker       = "docker"
	BackupSectionKVM          = "kvm"
	BackupSectionLXC          = "lxc"
	BackupSectionShares       = "shares"
	BackupSectionCron         = "cron"
	BackupSectionPreferences  = "preferences"
	BackupSectionZFSBlueprint = "zfs_blueprint"
	BackupSectionIdentity     = "identity"

	BackupTriggerManual     = "MANUAL"
	BackupTriggerScheduled  = "SCHEDULED"
	BackupTriggerPreRestore = "PRE_RESTORE"

	RestoreActionAdd       = "ADD"
	RestoreActionUpdate    = "UPDATE"
	RestoreActionUnchanged = "UNCHANGED"
	RestoreActionSkip      = "SKIP"
	RestoreActionConflict  = "CONFLICT"
)

// BackupManifest is stored as manifest.json at the root of every config backup bundle.
type BackupManifest struct {
	SchemaVersion   int               `json:"schema_version"`
	NaNVersion      string            `json:"nan_version"`
	Hostname        string            `json:"hostname"`
	CreatedAt       time.Time         `json:"created_at"`
	Description     string            `json:"description,omitempty"`
	Trigger         string            `json:"trigger"`
	IncludesSecrets bool              `json:"includes_secrets"`
	Sections        []string          `json:"sections"`
	Checksums       map[string]string `json:"checksums"` // relative archive path -> sha256 hex
}

// BackupEntry represents a single descriptor/config artifact inside a section.
type BackupEntry struct {
	Section string // e.g. "docker", "shares"
	Path    string // relative path inside section, e.g. "nextcloud/compose.yaml"
	Data    []byte
	Mode    uint32 // POSIX file mode, defaults to 0600 if 0
	Secret  bool   // true if entry contains credentials/keys
}

// ConfigBackup represents a persisted configuration & descriptor backup bundle.
type ConfigBackup struct {
	ID              string    `json:"id"`
	Description     string    `json:"description,omitempty"`
	Hostname        string    `json:"hostname"`
	NaNVersion      string    `json:"nan_version"`
	SchemaVersion   int       `json:"schema_version"`
	IncludesSecrets bool      `json:"includes_secrets"`
	Sections        []string  `json:"sections"`
	SizeBytes       int64     `json:"size_bytes"`
	SHA256          string    `json:"sha256"`
	Trigger         string    `json:"trigger"`
	FilePath        string    `json:"file_path,omitempty"`
	CreateTime      time.Time `json:"create_time"`
}

// ExportOptions controls what a BackupContributor exports.
type ExportOptions struct {
	IncludeSecrets bool
}

// RestoreOptions controls how a BackupContributor applies entries.
type RestoreOptions struct {
	OverwriteExisting bool
}

// RestoreItemDiff describes a planned change for a single descriptor file.
type RestoreItemDiff struct {
	Path   string
	Action string // ADD, UPDATE, UNCHANGED, SKIP, CONFLICT
	Detail string
}

// SectionDiff aggregates planned changes and warnings for one section.
type SectionDiff struct {
	Section  string
	Items    []RestoreItemDiff
	Warnings []string
}

// RestorePlan is the dry-run output before mutating host configuration.
type RestorePlan struct {
	BackupID        string
	Hostname        string
	NaNVersion      string
	SchemaVersion   int
	IncludesSecrets bool
	Sections        []SectionDiff
	Warnings        []string
}

// ApplyRestoreResult summarizes a completed restore operation.
type ApplyRestoreResult struct {
	SafetyBackupID  string
	AppliedSections []string
	Warnings        []string
}

// BackupSchedule defines the recurring local descriptor backup schedule.
type BackupSchedule struct {
	Enabled        bool      `json:"enabled"`
	Schedule       string    `json:"schedule"`
	Sections       []string  `json:"sections"`
	IncludeSecrets bool      `json:"include_secrets"`
	KeepLast       int       `json:"keep_last"`
	StorageDir     string    `json:"storage_dir"`
	LastRunTime    time.Time `json:"last_run_time,omitempty"`
	NextRunTime    time.Time `json:"next_run_time,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
}
