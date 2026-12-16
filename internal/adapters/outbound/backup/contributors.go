package backup

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sigxcpu/nas/internal/domain"
	"github.com/sigxcpu/nas/internal/ports"
	"gopkg.in/yaml.v3"
)

// =============================================================================
// 1. NaN Core Config Contributor (/etc/nas/config.yaml)
// =============================================================================

type ConfigContributor struct {
	configPath string
}

var _ ports.BackupContributor = (*ConfigContributor)(nil)

func NewConfigContributor(configPath string) *ConfigContributor {
	return &ConfigContributor{configPath: configPath}
}

func (c *ConfigContributor) Section() string { return domain.BackupSectionConfig }

func (c *ConfigContributor) Export(_ context.Context, opts domain.ExportOptions) ([]domain.BackupEntry, error) {
	if c.configPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(c.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !opts.IncludeSecrets {
		data = redactJWTSecret(data)
	}
	return []domain.BackupEntry{{
		Section: c.Section(),
		Path:    "config.yaml",
		Data:    data,
		Mode:    0o600,
		Secret:  opts.IncludeSecrets,
	}}, nil
}

func (c *ConfigContributor) PlanRestore(_ context.Context, entries []domain.BackupEntry) (*domain.SectionDiff, error) {
	diff := &domain.SectionDiff{Section: c.Section()}
	if c.configPath == "" {
		diff.Warnings = append(diff.Warnings, "no active config path configured on host")
		return diff, nil
	}
	for _, e := range entries {
		if e.Path != "config.yaml" {
			continue
		}
		diff.Items = append(diff.Items, diffFileOnDisk(c.configPath, e.Path, e.Data))
	}
	return diff, nil
}

func (c *ConfigContributor) ApplyRestore(_ context.Context, entries []domain.BackupEntry, opts domain.RestoreOptions) error {
	if c.configPath == "" {
		return nil
	}
	for _, e := range entries {
		if e.Path != "config.yaml" {
			continue
		}
		if err := applyFileToDisk(c.configPath, e.Data, 0o600, opts.OverwriteExisting); err != nil {
			return err
		}
	}
	return nil
}

func redactJWTSecret(raw []byte) []byte {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil || doc == nil {
		return raw
	}
	if srv, ok := doc["server"].(map[string]any); ok {
		if _, exists := srv["jwt_secret"]; exists {
			srv["jwt_secret"] = ""
		}
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return raw
	}
	return out
}

// =============================================================================
// 2. Docker Compose App Descriptors Contributor
// =============================================================================

type DockerContributor struct {
	unitsDir string
}

var _ ports.BackupContributor = (*DockerContributor)(nil)

func NewDockerContributor(unitsDir string) *DockerContributor {
	return &DockerContributor{unitsDir: unitsDir}
}

func (c *DockerContributor) Section() string { return domain.BackupSectionDocker }

func (c *DockerContributor) Export(_ context.Context, opts domain.ExportOptions) ([]domain.BackupEntry, error) {
	if c.unitsDir == "" {
		return nil, nil
	}
	dirEntries, err := os.ReadDir(c.unitsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var out []domain.BackupEntry
	for _, de := range dirEntries {
		name := de.Name()
		full := filepath.Join(c.unitsDir, name)
		if !de.IsDir() {
			if name == "registries.json" {
				if data, err := os.ReadFile(full); err == nil {
					out = append(out, domain.BackupEntry{
						Section: c.Section(),
						Path:    name,
						Data:    data,
						Mode:    0o600,
					})
				}
			}
			continue
		}

		// Per-app descriptor files only (compose.yaml, optional .env).
		composePath := filepath.Join(full, "compose.yaml")
		if data, err := os.ReadFile(composePath); err == nil {
			out = append(out, domain.BackupEntry{
				Section: c.Section(),
				Path:    filepath.ToSlash(filepath.Join(name, "compose.yaml")),
				Data:    data,
				Mode:    0o644,
			})
		}
		if opts.IncludeSecrets {
			envPath := filepath.Join(full, ".env")
			if data, err := os.ReadFile(envPath); err == nil {
				out = append(out, domain.BackupEntry{
					Section: c.Section(),
					Path:    filepath.ToSlash(filepath.Join(name, ".env")),
					Data:    data,
					Mode:    0o600,
					Secret:  true,
				})
			}
		}
	}
	return out, nil
}

func (c *DockerContributor) PlanRestore(_ context.Context, entries []domain.BackupEntry) (*domain.SectionDiff, error) {
	diff := &domain.SectionDiff{Section: c.Section()}
	for _, e := range entries {
		target, err := safeJoin(c.unitsDir, e.Path)
		if err != nil {
			diff.Warnings = append(diff.Warnings, err.Error())
			continue
		}
		diff.Items = append(diff.Items, diffFileOnDisk(target, e.Path, e.Data))

		if strings.HasSuffix(e.Path, "/compose.yaml") {
			for _, hostPath := range extractComposeBindPaths(e.Data) {
				if _, statErr := os.Stat(hostPath); os.IsNotExist(statErr) {
					diff.Warnings = append(diff.Warnings, fmt.Sprintf("%s references missing host path %s", e.Path, hostPath))
				}
			}
		}
	}
	return diff, nil
}

func (c *DockerContributor) ApplyRestore(_ context.Context, entries []domain.BackupEntry, opts domain.RestoreOptions) error {
	for _, e := range entries {
		target, err := safeJoin(c.unitsDir, e.Path)
		if err != nil {
			return err
		}
		mode := os.FileMode(e.Mode)
		if mode == 0 {
			mode = 0o600
		}
		if err := applyFileToDisk(target, e.Data, mode, opts.OverwriteExisting); err != nil {
			return err
		}
	}
	return nil
}

func extractComposeBindPaths(composeYAML []byte) []string {
	var doc struct {
		Services map[string]struct {
			Volumes []any `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(composeYAML, &doc); err != nil {
		return nil
	}
	var paths []string
	seen := make(map[string]struct{})
	for _, svc := range doc.Services {
		for _, v := range svc.Volumes {
			var src string
			switch val := v.(type) {
			case string:
				parts := strings.Split(val, ":")
				if len(parts) >= 2 && strings.HasPrefix(parts[0], "/") {
					src = parts[0]
				}
			case map[string]any:
				if t, _ := val["type"].(string); t == "" || t == "bind" {
					if s, _ := val["source"].(string); strings.HasPrefix(s, "/") {
						src = s
					}
				}
			}
			if src != "" {
				if _, ok := seen[src]; !ok {
					seen[src] = struct{}{}
					paths = append(paths, src)
				}
			}
		}
	}
	return paths
}

// =============================================================================
// 3. Shares Contributor (CIFS smb.nas.conf + WebDAV webdav_shares.json)
// =============================================================================

type SharesContributor struct {
	cifsConfigPath string
	webdavPath     string
}

var _ ports.BackupContributor = (*SharesContributor)(nil)

func NewSharesContributor(cifsConfigPath, sharesDir string) *SharesContributor {
	webdavPath := ""
	if sharesDir != "" {
		webdavPath = filepath.Join(sharesDir, "webdav_shares.json")
	}
	return &SharesContributor{
		cifsConfigPath: cifsConfigPath,
		webdavPath:     webdavPath,
	}
}

func (c *SharesContributor) Section() string { return domain.BackupSectionShares }

func (c *SharesContributor) Export(_ context.Context, _ domain.ExportOptions) ([]domain.BackupEntry, error) {
	var out []domain.BackupEntry
	if c.cifsConfigPath != "" {
		if data, err := os.ReadFile(c.cifsConfigPath); err == nil {
			out = append(out, domain.BackupEntry{
				Section: c.Section(),
				Path:    "smb.nas.conf",
				Data:    data,
				Mode:    0o644,
			})
		}
	}
	if c.webdavPath != "" {
		if data, err := os.ReadFile(c.webdavPath); err == nil {
			out = append(out, domain.BackupEntry{
				Section: c.Section(),
				Path:    "webdav_shares.json",
				Data:    data,
				Mode:    0o600,
			})
		}
	}
	return out, nil
}

func (c *SharesContributor) targetFor(rel string) string {
	switch rel {
	case "smb.nas.conf":
		return c.cifsConfigPath
	case "webdav_shares.json":
		return c.webdavPath
	default:
		return ""
	}
}

func (c *SharesContributor) PlanRestore(_ context.Context, entries []domain.BackupEntry) (*domain.SectionDiff, error) {
	diff := &domain.SectionDiff{Section: c.Section()}
	for _, e := range entries {
		target := c.targetFor(e.Path)
		if target == "" {
			continue
		}
		diff.Items = append(diff.Items, diffFileOnDisk(target, e.Path, e.Data))
	}
	return diff, nil
}

func (c *SharesContributor) ApplyRestore(_ context.Context, entries []domain.BackupEntry, opts domain.RestoreOptions) error {
	for _, e := range entries {
		target := c.targetFor(e.Path)
		if target == "" {
			continue
		}
		mode := os.FileMode(e.Mode)
		if mode == 0 {
			mode = 0o600
		}
		if err := applyFileToDisk(target, e.Data, mode, opts.OverwriteExisting); err != nil {
			return err
		}
	}
	return nil
}

// =============================================================================
// 4. Cron Jobs Contributor (<cronUnitsDir>/<jobID>/job.json, no run logs)
// =============================================================================

type CronContributor struct {
	cronDir string
}

var _ ports.BackupContributor = (*CronContributor)(nil)

func NewCronContributor(cronDir string) *CronContributor {
	return &CronContributor{cronDir: cronDir}
}

func (c *CronContributor) Section() string { return domain.BackupSectionCron }

func (c *CronContributor) Export(_ context.Context, _ domain.ExportOptions) ([]domain.BackupEntry, error) {
	if c.cronDir == "" {
		return nil, nil
	}
	dirEntries, err := os.ReadDir(c.cronDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []domain.BackupEntry
	for _, de := range dirEntries {
		if !de.IsDir() {
			continue
		}
		jobFile := filepath.Join(c.cronDir, de.Name(), "job.json")
		if data, err := os.ReadFile(jobFile); err == nil {
			out = append(out, domain.BackupEntry{
				Section: c.Section(),
				Path:    filepath.ToSlash(filepath.Join(de.Name(), "job.json")),
				Data:    data,
				Mode:    0o600,
			})
		}
	}
	return out, nil
}

func (c *CronContributor) PlanRestore(_ context.Context, entries []domain.BackupEntry) (*domain.SectionDiff, error) {
	diff := &domain.SectionDiff{Section: c.Section()}
	for _, e := range entries {
		target, err := safeJoin(c.cronDir, e.Path)
		if err != nil {
			diff.Warnings = append(diff.Warnings, err.Error())
			continue
		}
		diff.Items = append(diff.Items, diffFileOnDisk(target, e.Path, e.Data))
	}
	return diff, nil
}

func (c *CronContributor) ApplyRestore(_ context.Context, entries []domain.BackupEntry, opts domain.RestoreOptions) error {
	for _, e := range entries {
		target, err := safeJoin(c.cronDir, e.Path)
		if err != nil {
			return err
		}
		if err := applyFileToDisk(target, e.Data, 0o600, opts.OverwriteExisting); err != nil {
			return err
		}
	}
	return nil
}

// =============================================================================
// 5. Preferences Contributor (~/.config/nas_preferences.yaml)
// =============================================================================

type PreferencesContributor struct {
	prefsPath string
}

var _ ports.BackupContributor = (*PreferencesContributor)(nil)

func NewPreferencesContributor(prefsPath string) *PreferencesContributor {
	return &PreferencesContributor{prefsPath: prefsPath}
}

func (c *PreferencesContributor) Section() string { return domain.BackupSectionPreferences }

func (c *PreferencesContributor) Export(_ context.Context, _ domain.ExportOptions) ([]domain.BackupEntry, error) {
	if c.prefsPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(c.prefsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return []domain.BackupEntry{{
		Section: c.Section(),
		Path:    "nas_preferences.yaml",
		Data:    data,
		Mode:    0o600,
	}}, nil
}

func (c *PreferencesContributor) PlanRestore(_ context.Context, entries []domain.BackupEntry) (*domain.SectionDiff, error) {
	diff := &domain.SectionDiff{Section: c.Section()}
	if c.prefsPath == "" {
		return diff, nil
	}
	for _, e := range entries {
		if e.Path != "nas_preferences.yaml" {
			continue
		}
		diff.Items = append(diff.Items, diffFileOnDisk(c.prefsPath, e.Path, e.Data))
	}
	return diff, nil
}

func (c *PreferencesContributor) ApplyRestore(_ context.Context, entries []domain.BackupEntry, opts domain.RestoreOptions) error {
	if c.prefsPath == "" {
		return nil
	}
	for _, e := range entries {
		if e.Path != "nas_preferences.yaml" {
			continue
		}
		if err := applyFileToDisk(c.prefsPath, e.Data, 0o600, opts.OverwriteExisting); err != nil {
			return err
		}
	}
	return nil
}

// =============================================================================
// Shared File Diff & Safe Path Helpers
// =============================================================================

func diffFileOnDisk(diskPath, relPath string, incoming []byte) domain.RestoreItemDiff {
	existing, err := os.ReadFile(diskPath)
	if err != nil {
		if os.IsNotExist(err) {
			return domain.RestoreItemDiff{
				Path:   relPath,
				Action: domain.RestoreActionAdd,
				Detail: fmt.Sprintf("create %s (%d bytes)", diskPath, len(incoming)),
			}
		}
		return domain.RestoreItemDiff{
			Path:   relPath,
			Action: domain.RestoreActionConflict,
			Detail: fmt.Sprintf("cannot read %s: %v", diskPath, err),
		}
	}
	if bytes.Equal(existing, incoming) {
		return domain.RestoreItemDiff{
			Path:   relPath,
			Action: domain.RestoreActionUnchanged,
			Detail: "identical to current file",
		}
	}
	return domain.RestoreItemDiff{
		Path:   relPath,
		Action: domain.RestoreActionUpdate,
		Detail: fmt.Sprintf("overwrite %s (%d -> %d bytes)", diskPath, len(existing), len(incoming)),
	}
}

func applyFileToDisk(diskPath string, data []byte, mode os.FileMode, overwrite bool) error {
	if !overwrite {
		if _, err := os.Stat(diskPath); err == nil {
			return nil
		}
	}
	return atomicWriteFile(diskPath, data, mode)
}

func safeJoin(baseDir, rel string) (string, error) {
	if baseDir == "" {
		return "", fmt.Errorf("%w: target directory is not configured", domain.ErrInvalidArgument)
	}
	cleanBase := filepath.Clean(baseDir)
	joined := filepath.Clean(filepath.Join(cleanBase, filepath.FromSlash(rel)))
	if joined != cleanBase && !strings.HasPrefix(joined, cleanBase+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: path %q escapes base directory", domain.ErrInvalidArgument, rel)
	}
	return joined, nil
}
