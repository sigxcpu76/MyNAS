package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/sigxcpu/nas/internal/domain"
	"github.com/sigxcpu/nas/internal/ports"
)

var _ ports.BackupStore = (*FileStore)(nil)

var validBackupIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

const scheduleFileName = "schedule.json"

// FileStore persists config backup bundles and metadata as files under baseDir.
type FileStore struct {
	mu      sync.RWMutex
	baseDir string
}

func NewFileStore(baseDir string) *FileStore {
	if baseDir != "" {
		_ = os.MkdirAll(baseDir, 0o700)
	}
	return &FileStore{baseDir: baseDir}
}

func (s *FileStore) BaseDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.baseDir
}

func (s *FileStore) validateID(id string) error {
	if !validBackupIDRe.MatchString(id) || strings.Contains(id, "..") {
		return fmt.Errorf("%w: invalid backup id %q", domain.ErrInvalidArgument, id)
	}
	return nil
}

func (s *FileStore) bundlePath(id string) string {
	return filepath.Join(s.baseDir, id+".tar.gz")
}

func (s *FileStore) metaPath(id string) string {
	return filepath.Join(s.baseDir, id+".meta.json")
}

func (s *FileStore) ListBackups(_ context.Context) ([]domain.ConfigBackup, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read backup dir: %w", err)
	}

	var out []domain.ConfigBackup
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.baseDir, entry.Name()))
		if err != nil {
			continue
		}
		var meta domain.ConfigBackup
		if err := json.Unmarshal(data, &meta); err != nil {
			continue
		}
		meta.FilePath = s.bundlePath(meta.ID)
		out = append(out, meta)
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].CreateTime.After(out[j].CreateTime)
	})
	return out, nil
}

func (s *FileStore) GetBackup(_ context.Context, id string) (*domain.ConfigBackup, error) {
	if err := s.validateID(id); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := os.ReadFile(s.metaPath(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: config backup %q", domain.ErrNotFound, id)
		}
		return nil, fmt.Errorf("read backup metadata: %w", err)
	}
	var meta domain.ConfigBackup
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parse backup metadata: %w", err)
	}
	meta.FilePath = s.bundlePath(meta.ID)
	return &meta, nil
}

func (s *FileStore) SaveBackup(_ context.Context, meta domain.ConfigBackup, raw []byte) (*domain.ConfigBackup, error) {
	if err := s.validateID(meta.ID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup dir: %w", err)
	}

	bundleFile := s.bundlePath(meta.ID)
	meta.FilePath = bundleFile
	meta.SizeBytes = int64(len(raw))

	if err := atomicWriteFile(bundleFile, raw, 0o600); err != nil {
		return nil, fmt.Errorf("write backup bundle: %w", err)
	}

	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		_ = os.Remove(bundleFile)
		return nil, fmt.Errorf("marshal backup metadata: %w", err)
	}
	if err := atomicWriteFile(s.metaPath(meta.ID), metaBytes, 0o600); err != nil {
		_ = os.Remove(bundleFile)
		return nil, fmt.Errorf("write backup metadata: %w", err)
	}

	cp := meta
	return &cp, nil
}

func (s *FileStore) ReadBackup(ctx context.Context, id string) (*domain.ConfigBackup, []byte, error) {
	meta, err := s.GetBackup(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	raw, err := os.ReadFile(s.bundlePath(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("%w: backup bundle %q", domain.ErrNotFound, id)
		}
		return nil, nil, fmt.Errorf("read backup bundle: %w", err)
	}
	return meta, raw, nil
}

func (s *FileStore) DeleteBackup(_ context.Context, id string) error {
	if err := s.validateID(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	metaFile := s.metaPath(id)
	bundleFile := s.bundlePath(id)
	if _, err := os.Stat(metaFile); os.IsNotExist(err) {
		if _, bErr := os.Stat(bundleFile); os.IsNotExist(bErr) {
			return fmt.Errorf("%w: config backup %q", domain.ErrNotFound, id)
		}
	}
	_ = os.Remove(bundleFile)
	_ = os.Remove(metaFile)
	return nil
}

func (s *FileStore) PruneBackups(ctx context.Context, trigger string, keepLast int) (int, error) {
	if keepLast <= 0 {
		return 0, nil
	}
	all, err := s.ListBackups(ctx)
	if err != nil {
		return 0, err
	}
	var matching []domain.ConfigBackup
	for _, b := range all {
		if trigger == "" || b.Trigger == trigger {
			matching = append(matching, b)
		}
	}
	if len(matching) <= keepLast {
		return 0, nil
	}
	deleted := 0
	for _, b := range matching[keepLast:] {
		if err := s.DeleteBackup(ctx, b.ID); err == nil {
			deleted++
		}
	}
	return deleted, nil
}

func (s *FileStore) GetSchedule(_ context.Context) (*domain.BackupSchedule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	p := filepath.Join(s.baseDir, scheduleFileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return &domain.BackupSchedule{
				Enabled:    false,
				Schedule:   "0 3 * * *",
				KeepLast:   14,
				StorageDir: s.baseDir,
			}, nil
		}
		return nil, fmt.Errorf("read backup schedule: %w", err)
	}
	var sched domain.BackupSchedule
	if err := json.Unmarshal(data, &sched); err != nil {
		return nil, fmt.Errorf("parse backup schedule: %w", err)
	}
	if sched.StorageDir == "" {
		sched.StorageDir = s.baseDir
	}
	return &sched, nil
}

func (s *FileStore) SaveSchedule(_ context.Context, sched domain.BackupSchedule) (*domain.BackupSchedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.baseDir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup dir: %w", err)
	}
	if sched.StorageDir == "" {
		sched.StorageDir = s.baseDir
	}
	data, err := json.MarshalIndent(sched, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal backup schedule: %w", err)
	}
	if err := atomicWriteFile(filepath.Join(s.baseDir, scheduleFileName), data, 0o600); err != nil {
		return nil, fmt.Errorf("write backup schedule: %w", err)
	}
	cp := sched
	return &cp, nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
