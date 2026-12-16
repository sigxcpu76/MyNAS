package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/sigxcpu/nas/internal/domain"
	"github.com/sigxcpu/nas/internal/ports"
	"github.com/sigxcpu/nas/internal/version"
)

type BackupService struct {
	mu           sync.RWMutex
	store        ports.BackupStore
	codec        ports.BackupCodec
	contributors map[string]ports.BackupContributor
	cronEngine   *cron.Cron
	cronEntryID  cron.EntryID
	logger       *slog.Logger
	eventBus     *EventBus
	started      bool
}

func NewBackupService(store ports.BackupStore, codec ports.BackupCodec, contributors ...ports.BackupContributor) *BackupService {
	s := &BackupService{
		store:        store,
		codec:        codec,
		contributors: make(map[string]ports.BackupContributor),
		cronEngine:   cron.New(),
		logger:       slog.Default(),
	}
	for _, c := range contributors {
		if c != nil && c.Section() != "" {
			s.contributors[c.Section()] = c
		}
	}
	return s
}

func (s *BackupService) SetLogger(logger *slog.Logger) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if logger != nil {
		s.logger = logger
	}
}

func (s *BackupService) SetEventBus(bus *EventBus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.eventBus = bus
}

func (s *BackupService) RegisteredSections() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.contributors))
	for sec := range s.contributors {
		out = append(out, sec)
	}
	sort.Strings(out)
	return out
}

func (s *BackupService) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.cronEngine.Start()
	s.started = true
	s.mu.Unlock()

	sched, err := s.store.GetSchedule(ctx)
	if err != nil {
		return err
	}
	if sched.Enabled && strings.TrimSpace(sched.Schedule) != "" {
		return s.rescheduleLocked(sched)
	}
	return nil
}

func (s *BackupService) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		return nil
	}
	ctx := s.cronEngine.Stop()
	<-ctx.Done()
	s.started = false
	return nil
}

func (s *BackupService) ListBackups(ctx context.Context) ([]domain.ConfigBackup, error) {
	return s.store.ListBackups(ctx)
}

func (s *BackupService) GetBackup(ctx context.Context, id string) (*domain.ConfigBackup, error) {
	return s.store.GetBackup(ctx, id)
}

func (s *BackupService) DeleteBackup(ctx context.Context, id string) error {
	if err := s.store.DeleteBackup(ctx, id); err != nil {
		return err
	}
	s.publish("deleted", id, "Deleted config backup "+id)
	return nil
}

func (s *BackupService) DownloadBackup(ctx context.Context, id string) (*domain.ConfigBackup, []byte, error) {
	return s.store.ReadBackup(ctx, id)
}

func (s *BackupService) CreateBackup(ctx context.Context, description string, sections []string, includeSecrets bool, trigger string) (*domain.ConfigBackup, error) {
	if trigger == "" {
		trigger = domain.BackupTriggerManual
	}
	selected, err := s.resolveContributors(sections)
	if err != nil {
		return nil, err
	}

	var entries []domain.BackupEntry
	var includedSections []string
	opts := domain.ExportOptions{IncludeSecrets: includeSecrets}
	for _, c := range selected {
		secEntries, err := c.Export(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("export section %q: %w", c.Section(), err)
		}
		includedSections = append(includedSections, c.Section())
		entries = append(entries, secEntries...)
	}

	hostname, _ := os.Hostname()
	now := time.Now().UTC()
	manifest := domain.BackupManifest{
		SchemaVersion:   domain.BackupSchemaVersion,
		NaNVersion:      version.Version,
		Hostname:        hostname,
		CreatedAt:       now,
		Description:     description,
		Trigger:         trigger,
		IncludesSecrets: includeSecrets,
		Sections:        includedSections,
	}

	raw, finalManifest, err := s.codec.Encode(manifest, entries)
	if err != nil {
		return nil, fmt.Errorf("encode backup bundle: %w", err)
	}

	sum := sha256.Sum256(raw)
	id := generateBackupID(trigger, now)
	meta := domain.ConfigBackup{
		ID:              id,
		Description:     description,
		Hostname:        finalManifest.Hostname,
		NaNVersion:      finalManifest.NaNVersion,
		SchemaVersion:   finalManifest.SchemaVersion,
		IncludesSecrets: finalManifest.IncludesSecrets,
		Sections:        finalManifest.Sections,
		SizeBytes:       int64(len(raw)),
		SHA256:          hex.EncodeToString(sum[:]),
		Trigger:         trigger,
		CreateTime:      now,
	}

	saved, err := s.store.SaveBackup(ctx, meta, raw)
	if err != nil {
		return nil, err
	}
	s.publish("created", saved.ID, fmt.Sprintf("Created config backup %s (%d bytes)", saved.ID, saved.SizeBytes))
	return saved, nil
}

func (s *BackupService) PlanRestore(ctx context.Context, backupID string, bundleData []byte, sections []string) (*domain.RestorePlan, error) {
	raw, resolvedID, err := s.loadBundleBytes(ctx, backupID, bundleData)
	if err != nil {
		return nil, err
	}
	manifest, entries, err := s.codec.Decode(raw)
	if err != nil {
		return nil, err
	}

	bySection := groupEntriesBySection(entries)
	targetSections := filterSections(manifest.Sections, bySection, sections)

	plan := &domain.RestorePlan{
		BackupID:        resolvedID,
		Hostname:        manifest.Hostname,
		NaNVersion:      manifest.NaNVersion,
		SchemaVersion:   manifest.SchemaVersion,
		IncludesSecrets: manifest.IncludesSecrets,
	}

	host, _ := os.Hostname()
	if manifest.Hostname != "" && host != "" && manifest.Hostname != host {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("backup was created on host %q (current host is %q)", manifest.Hostname, host))
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, sec := range targetSections {
		c, ok := s.contributors[sec]
		if !ok {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("section %q is not registered on this host and will be skipped", sec))
			continue
		}
		secDiff, err := c.PlanRestore(ctx, bySection[sec])
		if err != nil {
			return nil, fmt.Errorf("plan restore section %q: %w", sec, err)
		}
		if secDiff != nil {
			plan.Sections = append(plan.Sections, *secDiff)
		}
	}
	return plan, nil
}

func (s *BackupService) ApplyRestore(ctx context.Context, backupID string, bundleData []byte, sections []string, createSafetyBackup, overwriteExisting bool) (*domain.ApplyRestoreResult, error) {
	raw, _, err := s.loadBundleBytes(ctx, backupID, bundleData)
	if err != nil {
		return nil, err
	}
	manifest, entries, err := s.codec.Decode(raw)
	if err != nil {
		return nil, err
	}

	bySection := groupEntriesBySection(entries)
	targetSections := filterSections(manifest.Sections, bySection, sections)

	res := &domain.ApplyRestoreResult{}

	if createSafetyBackup {
		safety, err := s.CreateBackup(ctx, "Automatic pre-restore safety backup", targetSections, true, domain.BackupTriggerPreRestore)
		if err != nil {
			return nil, fmt.Errorf("create pre-restore safety backup: %w", err)
		}
		res.SafetyBackupID = safety.ID
	}

	opts := domain.RestoreOptions{OverwriteExisting: overwriteExisting}
	for _, sec := range targetSections {
		s.mu.RLock()
		c, ok := s.contributors[sec]
		s.mu.RUnlock()
		if !ok {
			res.Warnings = append(res.Warnings, fmt.Sprintf("skipped unregistered section %q", sec))
			continue
		}
		if err := c.ApplyRestore(ctx, bySection[sec], opts); err != nil {
			return nil, fmt.Errorf("apply restore section %q: %w", sec, err)
		}
		res.AppliedSections = append(res.AppliedSections, sec)
	}

	s.publish("restored", backupID, fmt.Sprintf("Restored %d config sections", len(res.AppliedSections)))
	return res, nil
}

func (s *BackupService) GetSchedule(ctx context.Context) (*domain.BackupSchedule, error) {
	sched, err := s.store.GetSchedule(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	if s.cronEntryID != 0 {
		entry := s.cronEngine.Entry(s.cronEntryID)
		if !entry.Next.IsZero() {
			sched.NextRunTime = entry.Next
		}
	}
	s.mu.RUnlock()
	return sched, nil
}

func (s *BackupService) UpdateSchedule(ctx context.Context, sched domain.BackupSchedule) (*domain.BackupSchedule, error) {
	if sched.Enabled {
		if strings.TrimSpace(sched.Schedule) == "" {
			return nil, fmt.Errorf("%w: schedule expression is required when enabled", domain.ErrInvalidArgument)
		}
		if _, err := cron.ParseStandard(sched.Schedule); err != nil {
			return nil, fmt.Errorf("%w: invalid cron schedule %q: %v", domain.ErrInvalidArgument, sched.Schedule, err)
		}
	}
	if sched.KeepLast < 0 {
		return nil, fmt.Errorf("%w: keep_last cannot be negative", domain.ErrInvalidArgument)
	}

	saved, err := s.store.SaveSchedule(ctx, sched)
	if err != nil {
		return nil, err
	}
	if err := s.rescheduleLocked(saved); err != nil {
		return nil, err
	}
	return s.GetSchedule(ctx)
}

func (s *BackupService) rescheduleLocked(sched *domain.BackupSchedule) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cronEntryID != 0 {
		s.cronEngine.Remove(s.cronEntryID)
		s.cronEntryID = 0
	}
	if !sched.Enabled || strings.TrimSpace(sched.Schedule) == "" {
		return nil
	}

	entryID, err := s.cronEngine.AddFunc(sched.Schedule, func() {
		s.runScheduledBackup()
	})
	if err != nil {
		return fmt.Errorf("%w: invalid cron schedule: %v", domain.ErrInvalidArgument, err)
	}
	s.cronEntryID = entryID
	return nil
}

func (s *BackupService) runScheduledBackup() {
	ctx := context.Background()
	sched, err := s.store.GetSchedule(ctx)
	if err != nil || !sched.Enabled {
		return
	}

	_, err = s.CreateBackup(ctx, "Scheduled config backup", sched.Sections, sched.IncludeSecrets, domain.BackupTriggerScheduled)
	sched.LastRunTime = time.Now().UTC()
	if err != nil {
		sched.LastError = err.Error()
		s.logger.Error("scheduled config backup failed", "error", err)
	} else {
		sched.LastError = ""
		if sched.KeepLast > 0 {
			if _, pErr := s.store.PruneBackups(ctx, domain.BackupTriggerScheduled, sched.KeepLast); pErr != nil {
				s.logger.Warn("failed to prune scheduled config backups", "error", pErr)
			}
		}
	}
	_, _ = s.store.SaveSchedule(ctx, *sched)
}

func (s *BackupService) resolveContributors(sections []string) ([]ports.BackupContributor, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var names []string
	if len(sections) == 0 {
		for sec := range s.contributors {
			names = append(names, sec)
		}
		sort.Strings(names)
	} else {
		seen := make(map[string]struct{}, len(sections))
		for _, sec := range sections {
			sec = strings.TrimSpace(sec)
			if sec == "" {
				continue
			}
			if _, ok := s.contributors[sec]; !ok {
				return nil, fmt.Errorf("%w: unknown backup section %q", domain.ErrInvalidArgument, sec)
			}
			if _, dup := seen[sec]; !dup {
				seen[sec] = struct{}{}
				names = append(names, sec)
			}
		}
	}

	out := make([]ports.BackupContributor, 0, len(names))
	for _, n := range names {
		out = append(out, s.contributors[n])
	}
	return out, nil
}

func (s *BackupService) loadBundleBytes(ctx context.Context, backupID string, bundleData []byte) ([]byte, string, error) {
	if len(bundleData) > 0 {
		return bundleData, backupID, nil
	}
	if strings.TrimSpace(backupID) == "" {
		return nil, "", fmt.Errorf("%w: either backup name or bundle_data is required", domain.ErrInvalidArgument)
	}
	meta, raw, err := s.store.ReadBackup(ctx, backupID)
	if err != nil {
		return nil, "", err
	}
	return raw, meta.ID, nil
}

func (s *BackupService) publish(action, id, msg string) {
	s.mu.RLock()
	bus := s.eventBus
	s.mu.RUnlock()
	if bus != nil {
		bus.Publish(domain.NewEvent("backup", action, "configBackups/"+id, msg))
	}
}

func groupEntriesBySection(entries []domain.BackupEntry) map[string][]domain.BackupEntry {
	out := make(map[string][]domain.BackupEntry)
	for _, e := range entries {
		out[e.Section] = append(out[e.Section], e)
	}
	return out
}

func filterSections(manifestSections []string, bySection map[string][]domain.BackupEntry, requested []string) []string {
	if len(requested) > 0 {
		seen := make(map[string]struct{}, len(requested))
		var out []string
		for _, r := range requested {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			if _, dup := seen[r]; !dup {
				seen[r] = struct{}{}
				out = append(out, r)
			}
		}
		return out
	}
	if len(manifestSections) > 0 {
		cp := make([]string, len(manifestSections))
		copy(cp, manifestSections)
		return cp
	}
	out := make([]string, 0, len(bySection))
	for sec := range bySection {
		out = append(out, sec)
	}
	sort.Strings(out)
	return out
}

func generateBackupID(trigger string, now time.Time) string {
	prefix := "manual"
	switch trigger {
	case domain.BackupTriggerScheduled:
		prefix = "sched"
	case domain.BackupTriggerPreRestore:
		prefix = "pre-restore"
	}
	return fmt.Sprintf("%s-%s", prefix, now.UTC().Format("20060102-150405.000"))
}
