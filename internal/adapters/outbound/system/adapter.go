package system

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sigxcpu/nas/internal/config"
	"github.com/sigxcpu/nas/internal/domain"
	"github.com/sigxcpu/nas/internal/ports"
)

type Adapter struct {
	mu            sync.RWMutex
	zfsPort       ports.ZfsEnginePort
	prereqChecker ports.PrerequisiteCheckerPort
	cachedConfig  *domain.SystemConfig
	cachedTime    time.Time
	telemetry     *TelemetryCollector
}

func NewAdapter(zfsPort ports.ZfsEnginePort, prereqChecker ports.PrerequisiteCheckerPort) *Adapter {
	a := &Adapter{
		zfsPort:       zfsPort,
		prereqChecker: prereqChecker,
		telemetry:     NewTelemetryCollector(),
	}

	// Sync initial main pool from config
	cfg := config.GetGlobal()
	if cfg.System.MainPool != "" {
		prereqChecker.SetMainPool(cfg.System.MainPool)
	}

	// Pre-populate initial cached config so first calls return immediately without disk scan latency
	enabledModules := []string{"zfs"}
	if cfg.System.MainPool != "" {
		for _, mod := range []string{"kvm", "docker", "lxc", "cifs", "webdav"} {
			if ok, _ := prereqChecker.IsModuleEnabled(mod); ok {
				enabledModules = append(enabledModules, mod)
			}
		}
	}
	a.cachedConfig = &domain.SystemConfig{
		MainPool:       cfg.System.MainPool,
		ConfigFilePath: config.GetConfigPath(),
		AutoDiscover:   cfg.System.AutoDiscover,
		EnabledModules: enabledModules,
		WebdavPort:     int32(cfg.Server.WebdavPort),
		HttpsPort:      int32(cfg.Server.HTTPSPort),
	}
	a.cachedTime = time.Now()

	return a
}

func (a *Adapter) GetConfig(ctx context.Context) (*domain.SystemConfig, error) {
	a.mu.RLock()
	if a.cachedConfig != nil && time.Since(a.cachedTime) < 10*time.Second {
		cfgCopy := *a.cachedConfig
		a.mu.RUnlock()
		return &cfgCopy, nil
	}
	a.mu.RUnlock()

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cachedConfig != nil && time.Since(a.cachedTime) < 10*time.Second {
		cfgCopy := *a.cachedConfig
		return &cfgCopy, nil
	}

	cfg := config.GetGlobal()
	mainPool := cfg.System.MainPool

	systemDataset := ""
	systemMountpoint := ""
	isInit := false

	if mainPool != "" {
		systemDataset = fmt.Sprintf("%s/%s", mainPool, cfg.System.SystemDataset)
		poolMount := fmt.Sprintf("/mnt/%s", mainPool)
		if p, pErr := a.zfsPort.GetPool(ctx, mainPool); pErr == nil && p != nil && p.Mountpoint != "" && p.Mountpoint != "none" {
			poolMount = p.Mountpoint
		}
		systemMountpoint = fmt.Sprintf("%s/%s", strings.TrimRight(poolMount, "/"), cfg.System.SystemDataset)
		// Check if dataset exists
		if ds, err := a.zfsPort.GetDataset(ctx, mainPool, cfg.System.SystemDataset); err == nil && ds != nil {
			isInit = true
			if ds.Mountpoint != "" && ds.Mountpoint != "none" && ds.Mountpoint != "legacy" {
				systemMountpoint = ds.Mountpoint
			}
		}
	}

	enabledModules := []string{"zfs"}
	for _, mod := range []string{"kvm", "docker", "lxc", "cifs", "webdav"} {
		if ok, _ := a.prereqChecker.IsModuleEnabled(mod); ok {
			enabledModules = append(enabledModules, mod)
		}
	}

	discovered, _ := a.DiscoverPools(ctx)

	result := &domain.SystemConfig{
		MainPool:         mainPool,
		SystemDataset:    systemDataset,
		SystemMountpoint: systemMountpoint,
		IsInitialized:    isInit,
		EnabledModules:   enabledModules,
		ConfigFilePath:   config.GetConfigPath(),
		AutoDiscover:     cfg.System.AutoDiscover,
		DiscoveredPools:  discovered,
		WebdavPort:       int32(cfg.Server.WebdavPort),
		HttpsPort:        int32(cfg.Server.HTTPSPort),
	}

	a.cachedConfig = result
	a.cachedTime = time.Now()

	cfgCopy := *result
	return &cfgCopy, nil
}

func (a *Adapter) SelectMainPool(ctx context.Context, poolName string, autoImportExisting bool) (*domain.SystemConfig, error) {
	cleanPool := strings.TrimPrefix(strings.TrimSpace(poolName), "zfsPools/")
	if cleanPool == "" {
		return nil, fmt.Errorf("%w: pool name cannot be empty", domain.ErrInvalidArgument)
	}

	cfg := config.GetGlobal()
	existingMain := strings.TrimPrefix(strings.TrimSpace(cfg.System.MainPool), "zfsPools/")
	if existingMain != "" && existingMain != cleanPool {
		return nil, fmt.Errorf("%w: main storage pool is permanently locked to %q and cannot be changed", domain.ErrFailedPrecondition, existingMain)
	}

	// Verify pool exists in ZFS (attempt import if autoImportExisting or not yet imported)
	p, err := a.zfsPort.GetPool(ctx, cleanPool)
	if err != nil {
		if autoImportExisting {
			if impPool, impErr := a.zfsPort.ImportPool(ctx, cleanPool, true, "/mnt"); impErr == nil {
				p = impPool
				err = nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%w: pool %q does not exist or is not imported: %v", domain.ErrNotFound, cleanPool, err)
		}
	}

	dsName := cfg.System.SystemDataset
	if dsName == "" {
		dsName = ".nas-system"
	}

	datasetPath := fmt.Sprintf("%s/%s", cleanPool, dsName)
	poolMount := fmt.Sprintf("/mnt/%s", cleanPool)
	if p != nil && p.Mountpoint != "" && p.Mountpoint != "none" && p.Mountpoint != "legacy" {
		poolMount = p.Mountpoint
	}
	mountpoint := fmt.Sprintf("%s/%s", strings.TrimRight(poolMount, "/"), dsName)

	// Check if the system dataset already exists (re-installation / recovery case)
	existingDs, err := a.zfsPort.GetDataset(ctx, cleanPool, dsName)
	datasetExisted := (err == nil && existingDs != nil)

	if !datasetExisted {
		// Create system dataset
		_, createErr := a.zfsPort.CreateDataset(ctx, domain.ZfsDataset{
			PoolID:      cleanPool,
			ID:          dsName,
			DatasetPath: datasetPath,
			Mountpoint:  mountpoint,
		})
		if createErr != nil {
			return nil, fmt.Errorf("failed to create system dataset %s: %w", datasetPath, createErr)
		}
	} else if existingDs != nil && existingDs.Mountpoint != "" && existingDs.Mountpoint != "none" {
		mountpoint = existingDs.Mountpoint
	}

	// Initialize filesystem directories inside system dataset
	subdirs := []string{"config", "vm", "docker", "lxc", "shares", "catalog", "identity"}
	for _, sub := range subdirs {
		dir := filepath.Join(mountpoint, sub)
		_ = os.MkdirAll(dir, 0755)
	}

	// Automatically ensure ISOs repository dataset on main pool
	isosPath := fmt.Sprintf("%s/isos", cleanPool)
	isosMount := fmt.Sprintf("%s/isos", strings.TrimRight(poolMount, "/"))
	if _, err := a.zfsPort.GetDataset(ctx, cleanPool, "isos"); err != nil {
		_, _ = a.zfsPort.CreateDataset(ctx, domain.ZfsDataset{
			PoolID:      cleanPool,
			ID:          "isos",
			DatasetPath: isosPath,
			Mountpoint:  isosMount,
		})
	}
	_ = os.MkdirAll(isosMount, 0755)

	// Automatically ensure LXC templates repository dataset on main pool
	tmplPath := fmt.Sprintf("%s/lxc-templates", cleanPool)
	tmplMount := fmt.Sprintf("%s/lxc-templates", strings.TrimRight(poolMount, "/"))
	if _, err := a.zfsPort.GetDataset(ctx, cleanPool, "lxc-templates"); err != nil {
		_, _ = a.zfsPort.CreateDataset(ctx, domain.ZfsDataset{
			PoolID:      cleanPool,
			ID:          "lxc-templates",
			DatasetPath: tmplPath,
			Mountpoint:  tmplMount,
		})
	}
	_ = os.MkdirAll(tmplMount, 0755)

	poolConfigFile := filepath.Join(mountpoint, "config", "config.yaml")

	// If dataset existed and config.yaml exists on the pool, discover/load its configuration!
	if datasetExisted && autoImportExisting {
		if _, statErr := os.Stat(poolConfigFile); statErr == nil {
			if poolCfg, _, loadErr := config.Load(poolConfigFile); loadErr == nil && poolCfg != nil {
				// Re-discovered config from imported pool!
				cfg.Modules = poolCfg.Modules
				if poolCfg.Server.JWTSecret != "" {
					cfg.Server.JWTSecret = poolCfg.Server.JWTSecret
				}
			}
		}
	}

	// Update main pool in config
	cfg.System.MainPool = cleanPool
	a.prereqChecker.SetMainPool(cleanPool)

	// Save config both to host config path and to pool dataset config
	localPath := config.GetConfigPath()
	if localPath == "" {
		localPath = "config.yaml"
	}
	_ = config.Save(cfg, localPath)
	_ = config.Save(cfg, poolConfigFile)
	_ = a.zfsPort.SyncCacheFile(ctx)
	_, _ = EnsureDockerMountDependencies(nil, cleanPool)

	a.mu.Lock()
	a.cachedTime = time.Time{}
	a.mu.Unlock()

	return a.GetConfig(ctx)
}

func (a *Adapter) DiscoverPools(ctx context.Context) ([]domain.DiscoveredPool, error) {
	pools, err := a.zfsPort.ListPools(ctx)
	if err != nil {
		pools = nil
	}

	cfg := config.GetGlobal()
	dsName := cfg.System.SystemDataset
	if dsName == "" {
		dsName = ".nas-system"
	}

	var results []domain.DiscoveredPool

	for _, p := range pools {
		cleanID := strings.TrimPrefix(p.ID, "zfsPools/")
		hasSys := false
		poolMount := fmt.Sprintf("/mnt/%s", cleanID)
		if p.Mountpoint != "" && p.Mountpoint != "none" && p.Mountpoint != "legacy" {
			poolMount = p.Mountpoint
		}
		mp := fmt.Sprintf("%s/%s", strings.TrimRight(poolMount, "/"), dsName)
		lastMod := time.Now().UTC().Format(time.RFC3339)

		// Check if dataset exists
		if ds, dsErr := a.zfsPort.GetDataset(ctx, cleanID, dsName); dsErr == nil && ds != nil {
			hasSys = true
			if ds.Mountpoint != "" && ds.Mountpoint != "none" {
				mp = ds.Mountpoint
			}
			poolCfgPath := filepath.Join(mp, "config", "config.yaml")
			if fi, fiErr := os.Stat(poolCfgPath); fiErr == nil {
				lastMod = fi.ModTime().UTC().Format(time.RFC3339)
			}
		}

		results = append(results, domain.DiscoveredPool{
			PoolName:      cleanID,
			HasNasSystem:  hasSys,
			ConfigVersion: "1.0",
			LastModified:  lastMod,
			IsImported:    true,
			DatasetPath:   fmt.Sprintf("%s/%s", cleanID, dsName),
			Mountpoint:    mp,
		})
	}

	// Also check unimported pools via `zpool import` if host zpool binary is available
	if unimported, err := listUnimportedHostPools(ctx); err == nil {
		for _, name := range unimported {
			results = append(results, domain.DiscoveredPool{
				PoolName:      name,
				HasNasSystem:  false, // cannot verify dataset until imported
				ConfigVersion: "1.0",
				LastModified:  time.Now().UTC().Format(time.RFC3339),
				IsImported:    false,
				DatasetPath:   fmt.Sprintf("%s/%s", name, dsName),
				Mountpoint:    "",
			})
		}
	}

	return results, nil
}

func parseUnimportedPools(out string) []string {
	if strings.Contains(strings.ToLower(out), "no pools available to import") || !strings.Contains(out, "pool:") {
		return nil
	}

	var pools []string
	rawPools := strings.Split("\n"+out, "\n  pool: ")
	if len(rawPools) <= 1 {
		rawPools = strings.Split("\n"+out, "\npool: ")
	}

	for i, sec := range rawPools {
		if i == 0 {
			continue
		}
		sec = strings.TrimSpace(sec)
		if sec == "" {
			continue
		}
		lines := strings.Split(sec, "\n")
		firstLine := strings.TrimSpace(lines[0])
		firstLine = strings.TrimPrefix(firstLine, "pool:")
		poolName := strings.TrimSpace(firstLine)
		if poolName == "" || strings.ContainsAny(poolName, " \t\r\n") {
			continue
		}

		inConfig := false
		hasZvol := false
		for _, line := range lines[1:] {
			trimmed := strings.TrimSpace(line)
			if trimmed == "config:" {
				inConfig = true
				continue
			}
			if inConfig && trimmed != "" {
				fields := strings.Fields(trimmed)
				if len(fields) > 0 {
					dev := fields[0]
					if domain.IsZvolDevice(dev) {
						hasZvol = true
						break
					}
				}
			}
		}

		if !hasZvol {
			pools = append(pools, poolName)
		}
	}
	return pools
}

func listUnimportedHostPools(ctx context.Context) ([]string, error) {
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	args := []string{"import"}
	// Instruct zpool to search real physical disk paths and ignore /dev/zd* zvols
	if _, err := os.Stat("/dev/disk/by-id"); err == nil {
		args = append(args, "-d", "/dev/disk/by-id")
	}
	if _, err := os.Stat("/dev/disk/by-path"); err == nil {
		args = append(args, "-d", "/dev/disk/by-path")
	}

	cmd := exec.CommandContext(tctx, "zpool", args...)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return nil, err
	}

	return parseUnimportedPools(string(out)), nil
}

func (a *Adapter) GetTelemetry(ctx context.Context) (*domain.SystemTelemetry, error) {
	if a.telemetry == nil {
		a.telemetry = NewTelemetryCollector()
	}
	return a.telemetry.Collect(ctx)
}
