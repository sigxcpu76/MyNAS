package grpcadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/sigxcpu/nas/internal/application"
	"github.com/sigxcpu/nas/internal/domain"
	nasv1 "github.com/sigxcpu/nas/internal/gen/nas/v1"
	"github.com/sigxcpu/nas/internal/updater"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/resourcename"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	patternDisk            = "disks/{disk}"
	patternPrerequisite    = "prerequisites/{prerequisite}"
	patternZfsPool         = "zfsPools/{zfs_pool}"
	patternZfsDataset      = "zfsPools/{zfs_pool}/datasets/{dataset}"
	patternZfsVolume       = "zfsPools/{zfs_pool}/volumes/{volume}"
	patternVirtualMachine         = "virtualMachines/{virtual_machine}"
	patternVirtualMachineSnapshot = "virtualMachines/{virtual_machine}/snapshots/{snapshot}"
	patternDockerContainer = "dockerContainers/{docker_container}"
	patternDockerApp       = "dockerApps/{docker_app}"
	patternDockerRegistry  = "dockerRegistries/{docker_registry}"
	patternLxcContainer    = "lxcContainers/{lxc_container}"
	patternCifsShare       = "cifsShares/{cifs_share}"
	patternWebdavShare     = "webdavShares/{webdav_share}"
	patternUser            = "users/{user}"
	patternGroup           = "groups/{group}"
	patternCronJob         = "cronJobs/{cron_job}"
)

type Server struct {
	nasv1.UnimplementedNasServiceServer
	system    *application.SystemService
	prereq    *application.PrerequisiteService
	disk      *application.DiskService
	zfs       *application.ZfsService
	kvm       *application.KvmService
	docker    *application.DockerService
	dockerApp  *application.DockerAppService
	lxc        *application.LxcService
	lxcCatalog *application.LxcCatalogService
	share      *application.ShareService
	identity   *application.IdentityService
	catalog    *application.CatalogService
	registry   *application.DockerRegistryService
	cron        *application.CronJobService
	backup      *application.BackupService
	preferences *application.PreferencesService
	eventBus   *application.EventBus
	updater    *updater.Updater
}

// SetPreferencesService enables per-user preference storage.
func (s *Server) SetPreferencesService(svc *application.PreferencesService) {
	s.preferences = svc
}

// SetCronJobService enables the native scheduled tasks / CronJob RPCs.
func (s *Server) SetCronJobService(svc *application.CronJobService) {
	s.cron = svc
}

// SetBackupService enables configuration & descriptor backup/restore RPCs.
func (s *Server) SetBackupService(svc *application.BackupService) {
	s.backup = svc
}

// SetEventBus enables real-time gRPC streaming and reactive watch notifications.
func (s *Server) SetEventBus(bus *application.EventBus) {
	s.eventBus = bus
}

// SetRegistryService enables the container registry credential RPCs.
func (s *Server) SetRegistryService(svc *application.DockerRegistryService) {
	s.registry = svc
}

// SetLxcCatalogService enables the LXC application catalog RPCs.
func (s *Server) SetLxcCatalogService(svc *application.LxcCatalogService) {
	s.lxcCatalog = svc
}

func NewServer(
	system *application.SystemService,
	prereq *application.PrerequisiteService,
	disk *application.DiskService,
	zfs *application.ZfsService,
	kvm *application.KvmService,
	docker *application.DockerService,
	dockerApp *application.DockerAppService,
	lxc *application.LxcService,
	share *application.ShareService,
	identity *application.IdentityService,
	catalog *application.CatalogService,
) *Server {
	return &Server{
		system:    system,
		prereq:    prereq,
		disk:      disk,
		zfs:       zfs,
		kvm:       kvm,
		docker:    docker,
		dockerApp: dockerApp,
		lxc:       lxc,
		share:     share,
		identity:  identity,
		catalog:   catalog,
		updater:   updater.New(""),
	}
}

// =============================================================================
// Auth
// =============================================================================

func (s *Server) Login(ctx context.Context, req *nasv1.LoginRequest) (*nasv1.LoginResponse, error) {
	token, expiresIn, user, err := s.identity.Login(ctx, req.GetUsername(), req.GetPassword())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return &nasv1.LoginResponse{
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   expiresIn,
		User:        toProtoUser(*user),
	}, nil
}

func (s *Server) GetCurrentUser(ctx context.Context, req *nasv1.GetCurrentUserRequest) (*nasv1.User, error) {
	u, err := s.resolveCallerUser(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoUser(*u), nil
}

func (s *Server) resolveCallerUser(ctx context.Context) (*domain.User, error) {
	if u := CallerFromContext(ctx); u != nil {
		return u, nil
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		authVals := md.Get("authorization")
		if len(authVals) > 0 && s.identity != nil {
			u, err := s.identity.VerifyToken(ctx, authVals[0])
			if err == nil && u != nil {
				return u, nil
			}
		}
	}
	return nil, domain.ErrUnauthorized
}

func (s *Server) GetUserPreferences(ctx context.Context, req *nasv1.GetUserPreferencesRequest) (*nasv1.UserPreferences, error) {
	u, err := s.resolveCallerUser(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	if s.preferences == nil {
		return &nasv1.UserPreferences{
			Dashboard: &nasv1.DashboardPreferences{
				ColumnCount: 3,
			},
		}, nil
	}
	prefs, err := s.preferences.GetPreferences(ctx, u)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoUserPreferences(*prefs), nil
}

func (s *Server) UpdateUserPreferences(ctx context.Context, req *nasv1.UpdateUserPreferencesRequest) (*nasv1.UserPreferences, error) {
	u, err := s.resolveCallerUser(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	if s.preferences == nil {
		return nil, status.Error(codes.FailedPrecondition, "preferences service not configured")
	}
	domainPrefs := fromProtoUserPreferences(req.GetPreferences())
	updated, err := s.preferences.UpdatePreferences(ctx, u, &domainPrefs)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoUserPreferences(*updated), nil
}

func toProtoUserPreferences(p domain.UserPreferences) *nasv1.UserPreferences {
	resp := &nasv1.UserPreferences{
		Dashboard: &nasv1.DashboardPreferences{
			ColumnCount: p.Dashboard.ColumnCount,
			Layout:      make([]*nasv1.DashboardWidgetPreference, len(p.Dashboard.Layout)),
		},
		Custom: make(map[string]string),
	}
	for i, w := range p.Dashboard.Layout {
		resp.Dashboard.Layout[i] = &nasv1.DashboardWidgetPreference{
			Id:   w.ID,
			Type: w.Type,
			Lane: w.Lane,
			X:    w.X,
			Y:    w.Y,
			W:    w.W,
			H:    w.H,
		}
	}
	for k, v := range p.Custom {
		resp.Custom[k] = fmt.Sprintf("%v", v)
	}
	return resp
}

func fromProtoUserPreferences(p *nasv1.UserPreferences) domain.UserPreferences {
	prefs := domain.UserPreferences{}
	if p == nil {
		return prefs
	}
	if p.Dashboard != nil {
		prefs.Dashboard.ColumnCount = p.Dashboard.ColumnCount
		for _, w := range p.Dashboard.Layout {
			if w != nil {
				prefs.Dashboard.Layout = append(prefs.Dashboard.Layout, domain.DashboardWidgetPreference{
					ID:   w.Id,
					Type: w.Type,
					Lane: w.Lane,
					X:    w.X,
					Y:    w.Y,
					W:    w.W,
					H:    w.H,
				})
			}
		}
	}
	if p.Custom != nil {
		prefs.Custom = make(map[string]any)
		for k, v := range p.Custom {
			prefs.Custom[k] = v
		}
	}
	return prefs
}


// =============================================================================
// System Configuration & Main Pool Management
// =============================================================================

func (s *Server) GetSystemConfig(ctx context.Context, req *nasv1.GetSystemConfigRequest) (*nasv1.SystemConfig, error) {
	if s.system == nil {
		return &nasv1.SystemConfig{}, nil
	}
	cfg, err := s.system.GetConfig(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoSystemConfig(cfg), nil
}

func (s *Server) UpdateSystemConfig(ctx context.Context, req *nasv1.UpdateSystemConfigRequest) (*nasv1.SystemConfig, error) {
	if s.system == nil {
		return &nasv1.SystemConfig{}, nil
	}
	pool := req.GetSystemConfig().GetMainPool()
	if pool != "" {
		cfg, err := s.system.SelectMainPool(ctx, pool, true)
		if err != nil {
			return nil, ToGRPCError(err)
		}
		return toProtoSystemConfig(cfg), nil
	}
	cfg, err := s.system.GetConfig(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoSystemConfig(cfg), nil
}

func (s *Server) SelectMainPool(ctx context.Context, req *nasv1.SelectMainPoolRequest) (*nasv1.SystemConfig, error) {
	if s.system == nil {
		return nil, status.Errorf(codes.Unimplemented, "system service not configured")
	}
	cfg, err := s.system.SelectMainPool(ctx, req.GetPoolName(), req.GetAutoImportExisting())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoSystemConfig(cfg), nil
}

func (s *Server) DiscoverPools(ctx context.Context, req *nasv1.DiscoverPoolsRequest) (*nasv1.DiscoverPoolsResponse, error) {
	if s.system == nil {
		return &nasv1.DiscoverPoolsResponse{}, nil
	}
	pools, err := s.system.DiscoverPools(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	var out []*nasv1.DiscoveredPool
	for _, p := range pools {
		out = append(out, toProtoDiscoveredPool(p))
	}
	return &nasv1.DiscoverPoolsResponse{Pools: out}, nil
}

func (s *Server) GetSystemTelemetry(ctx context.Context, req *nasv1.GetSystemTelemetryRequest) (*nasv1.SystemTelemetry, error) {
	if s.system == nil {
		return &nasv1.SystemTelemetry{}, nil
	}
	telem, err := s.system.GetTelemetry(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoSystemTelemetry(telem), nil
}

func (s *Server) CheckSystemUpdate(ctx context.Context, req *nasv1.CheckSystemUpdateRequest) (*nasv1.CheckSystemUpdateResponse, error) {
	if s.updater == nil {
		s.updater = updater.New("")
	}
	res, err := s.updater.Check(ctx, req.GetForceRefresh(), req.GetTargetVersion())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to check for updates: %v", err)
	}
	return &nasv1.CheckSystemUpdateResponse{
		CurrentVersion:   res.CurrentVersion,
		LatestVersion:    res.LatestVersion,
		UpdateAvailable:  res.UpdateAvailable,
		ReleaseUrl:       res.ReleaseURL,
		ReleaseNotes:     res.ReleaseNotes,
		PublishedAt:      res.PublishedAt.Format(time.RFC3339),
		DownloadUrl:      res.DownloadURL,
		BinarySizeBytes:  res.BinarySizeBytes,
		ExpectedSha256:   res.ExpectedSHA256,
		CurrentCommit:    res.CurrentCommit,
		CurrentBuildDate: res.CurrentBuildDate,
		BinaryPath:       res.BinaryPath,
	}, nil
}

func (s *Server) ApplySystemUpdate(ctx context.Context, req *nasv1.ApplySystemUpdateRequest) (*nasv1.ApplySystemUpdateResponse, error) {
	if s.updater == nil {
		s.updater = updater.New("")
	}
	res, err := s.updater.Apply(ctx, req.GetTargetVersion(), req.GetRestartService())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to apply update: %v", err)
	}
	return &nasv1.ApplySystemUpdateResponse{
		Success:           res.Success,
		Message:           res.Message,
		UpdatedVersion:    res.UpdatedVersion,
		PreviousVersion:   res.PreviousVersion,
		ServiceRestarting: res.ServiceRestarting,
	}, nil
}

// =============================================================================
// Prerequisites
// =============================================================================

func (s *Server) ListPrerequisites(ctx context.Context, req *nasv1.ListPrerequisitesRequest) (*nasv1.ListPrerequisitesResponse, error) {
	report, err := s.prereq.GetReport(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}

	items := report.All
	if req.GetFilter() != "" {
		filtered, err := s.prereq.ListPrerequisites(ctx, req.GetFilter())
		if err != nil {
			return nil, ToGRPCError(err)
		}
		items = filtered
	}

	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.Prerequisite, 0, len(paged))
	for _, p := range paged {
		out = append(out, toProtoPrerequisite(p))
	}

	missing := make([]*nasv1.Prerequisite, 0, len(report.Missing))
	for _, p := range report.Missing {
		missing = append(missing, toProtoPrerequisite(p))
	}
	installed := make([]*nasv1.Prerequisite, 0, len(report.Installed))
	for _, p := range report.Installed {
		installed = append(installed, toProtoPrerequisite(p))
	}

	return &nasv1.ListPrerequisitesResponse{
		Prerequisites:          out,
		NextPageToken:          nextToken,
		TotalSize:              total,
		LinuxFlavor:            toProtoLinuxFlavor(report.LinuxFlavor),
		MissingPrerequisites:   missing,
		InstalledPrerequisites: installed,
		RemediationScript:      report.RemediationScript,
		IsFullyCompliant:       report.IsFullyCompliant,
	}, nil
}

func (s *Server) GetPrerequisite(ctx context.Context, req *nasv1.GetPrerequisiteRequest) (*nasv1.Prerequisite, error) {
	id, err := ParseSingleResourceID(patternPrerequisite, req.GetName())
	if err != nil {
		return nil, err
	}
	item, err := s.prereq.GetPrerequisite(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoPrerequisite(*item), nil
}

func (s *Server) CheckPrerequisites(ctx context.Context, req *nasv1.CheckPrerequisitesRequest) (*nasv1.CheckPrerequisitesResponse, error) {
	report, err := s.prereq.GetReport(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	out := make([]*nasv1.Prerequisite, 0, len(report.All))
	for _, p := range report.All {
		out = append(out, toProtoPrerequisite(p))
	}
	missing := make([]*nasv1.Prerequisite, 0, len(report.Missing))
	for _, p := range report.Missing {
		missing = append(missing, toProtoPrerequisite(p))
	}
	installed := make([]*nasv1.Prerequisite, 0, len(report.Installed))
	for _, p := range report.Installed {
		installed = append(installed, toProtoPrerequisite(p))
	}
	return &nasv1.CheckPrerequisitesResponse{
		Prerequisites:          out,
		InstalledCount:        int32(len(report.Installed)),
		MissingCount:          int32(len(report.Missing)),
		LinuxFlavor:            toProtoLinuxFlavor(report.LinuxFlavor),
		MissingPrerequisites:   missing,
		InstalledPrerequisites: installed,
		RemediationScript:      report.RemediationScript,
		IsFullyCompliant:       report.IsFullyCompliant,
	}, nil
}

// =============================================================================
// Disks & Storage Block Devices
// =============================================================================

func (s *Server) ListDisks(ctx context.Context, req *nasv1.ListDisksRequest) (*nasv1.ListDisksResponse, error) {
	disks, err := s.disk.ListDisks(ctx, req.GetFilter())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(disks, func(i, j int) bool { return disks[i].DiskID < disks[j].DiskID })
	paged, nextToken, total, err := PaginateSlice(disks, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.Disk, 0, len(paged))
	for _, d := range paged {
		out = append(out, toProtoDisk(d))
	}
	return &nasv1.ListDisksResponse{
		Disks:         out,
		NextPageToken: nextToken,
		TotalSize:     int32(total),
	}, nil
}

func (s *Server) GetDisk(ctx context.Context, req *nasv1.GetDiskRequest) (*nasv1.Disk, error) {
	var diskID string
	if err := resourcename.Sscan(req.GetName(), patternDisk, &diskID); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid disk name %q: %v", req.GetName(), err)
	}
	d, err := s.disk.GetDisk(ctx, diskID)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoDisk(*d), nil
}

func toProtoDisk(d domain.Disk) *nasv1.Disk {
	name := d.Name
	if name == "" {
		name = "disks/" + d.DiskID
	}
	var parts []*nasv1.DiskPartition
	for _, p := range d.Partitions {
		parts = append(parts, &nasv1.DiskPartition{
			Name:          p.Name,
			DevicePath:    p.DevicePath,
			SizeBytes:     p.SizeBytes,
			Fstype:        p.FSType,
			Mountpoint:    p.Mountpoint,
			Label:         p.Label,
			OwningZfsPool: p.OwningZfsPool,
			Aliases:       p.Aliases,
			IsSystem:      p.IsSystem,
		})
	}
	var smartParams []*nasv1.SmartParameter
	for _, sp := range d.SmartParameters {
		smartParams = append(smartParams, &nasv1.SmartParameter{
			Id:          sp.ID,
			Name:        sp.Name,
			Value:       sp.Value,
			Worst:       sp.Worst,
			Threshold:   sp.Threshold,
			RawValue:    sp.RawValue,
			Status:      sp.Status,
			Type:        sp.Type,
			Description: sp.Description,
		})
	}
	return &nasv1.Disk{
		Name:               name,
		DiskId:             d.DiskID,
		DevicePath:         d.DevicePath,
		SizeBytes:          d.SizeBytes,
		Model:              d.Model,
		Serial:             d.Serial,
		Vendor:             d.Vendor,
		Transport:          d.Transport,
		Rotational:         d.Rotational,
		Type:               d.Type,
		FirmwareRev:        d.FirmwareRev,
		State:              d.State,
		Removable:          d.Removable,
		LogicalBlockSize:   d.LogicalBlockSize,
		PhysicalBlockSize:  d.PhysicalBlockSize,
		TemperatureCelsius: d.TemperatureCelsius,
		SmartStatus:        d.SmartStatus,
		HealthPercentage:   d.HealthPercentage,
		OwningZfsPool:      d.OwningZfsPool,
		Partitions:         parts,
		SmartParameters:    smartParams,
		PowerOnHours:       d.PowerOnHours,
		PowerCycleCount:    d.PowerCycleCount,
		UnsafeShutdowns:    d.UnsafeShutdowns,
		MediaErrors:        d.MediaErrors,
		TotalBytesRead:     d.TotalBytesRead,
		TotalBytesWritten:  d.TotalBytesWritten,
		ReallocatedSectors: d.ReallocatedSectors,
		PendingSectors:     d.PendingSectors,
		Aliases:            d.Aliases,
		IsSystem:           d.IsSystem,
	}
}

// =============================================================================
// ZFS Pools, Datasets, Volumes
// =============================================================================

func (s *Server) ListZfsPools(ctx context.Context, req *nasv1.ListZfsPoolsRequest) (*nasv1.ListZfsPoolsResponse, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	pools, err := s.zfs.ListPools(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].ID < pools[j].ID })
	paged, nextToken, total, err := PaginateSlice(pools, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.ZfsPool, 0, len(paged))
	for _, p := range paged {
		out = append(out, toProtoZfsPool(p))
	}
	return &nasv1.ListZfsPoolsResponse{
		ZfsPools:      out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetZfsPool(ctx context.Context, req *nasv1.GetZfsPoolRequest) (*nasv1.ZfsPool, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternZfsPool, req.GetName())
	if err != nil {
		return nil, err
	}
	pool, err := s.zfs.GetPool(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsPool(*pool), nil
}

func (s *Server) CreateZfsPool(ctx context.Context, req *nasv1.CreateZfsPoolRequest) (*nasv1.ZfsPool, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id := req.GetZfsPoolId()
	if id == "" && req.GetZfsPool() != nil {
		id = strings.TrimPrefix(req.GetZfsPool().GetName(), "zfsPools/")
		if id == "" {
			id = req.GetZfsPool().GetPoolName()
		}
	}
	p := req.GetZfsPool()
	var vdevs []domain.ZfsVdev
	for _, v := range p.GetVdevs() {
		vdevs = append(vdevs, fromProtoZfsVdev(v))
	}
	created, err := s.zfs.CreatePool(ctx, domain.ZfsPool{
		ID:          id,
		VdevLayout:  p.GetVdevLayout(),
		Devices:     p.GetDevices(),
		Mountpoint:  p.GetMountpoint(),
		Compression: p.GetCompression(),
		Vdevs:       vdevs,
		Force:       req.GetForce(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsPool(*created), nil
}

func (s *Server) DeleteZfsPool(ctx context.Context, req *nasv1.DeleteZfsPoolRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternZfsPool, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.zfs.DeletePool(ctx, id, req.GetForce()); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) ExportZfsPool(ctx context.Context, req *nasv1.ExportZfsPoolRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternZfsPool, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.zfs.ExportPool(ctx, id, req.GetForce()); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) ImportZfsPool(ctx context.Context, req *nasv1.ImportZfsPoolRequest) (*nasv1.ZfsPool, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	pool, err := s.zfs.ImportPool(ctx, req.GetPoolName(), req.GetForce(), req.GetAltroot())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsPool(*pool), nil
}

func (s *Server) ScrubZfsPool(ctx context.Context, req *nasv1.ScrubZfsPoolRequest) (*nasv1.ZfsPool, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternZfsPool, req.GetName())
	if err != nil {
		return nil, err
	}
	pool, err := s.zfs.ScrubPool(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsPool(*pool), nil
}

func (s *Server) UpdateZfsPool(ctx context.Context, req *nasv1.UpdateZfsPoolRequest) (*nasv1.ZfsPool, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	if req.GetZfsPool() == nil {
		return nil, status.Error(codes.InvalidArgument, "zfs_pool is required")
	}
	id, err := ParseSingleResourceID(patternZfsPool, req.GetZfsPool().GetName())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	update := domain.ZfsPoolUpdate{
		Sync:        req.GetZfsPool().GetSync(),
		Autotrim:    req.GetZfsPool().GetAutotrim(),
		Compression: req.GetZfsPool().GetCompression(),
	}
	updated, err := s.zfs.UpdatePool(ctx, id, update)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsPool(*updated), nil
}

func (s *Server) AddZfsPoolVdev(ctx context.Context, req *nasv1.AddZfsPoolVdevRequest) (*nasv1.ZfsPool, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternZfsPool, req.GetName())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	vdevReq := domain.ZfsAddVdevRequest{
		Type:    req.GetType(),
		Layout:  req.GetLayout(),
		Devices: req.GetDevices(),
	}
	updated, err := s.zfs.AddVdev(ctx, id, vdevReq)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsPool(*updated), nil
}

func (s *Server) RemoveZfsPoolVdev(ctx context.Context, req *nasv1.RemoveZfsPoolVdevRequest) (*nasv1.ZfsPool, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternZfsPool, req.GetName())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	updated, err := s.zfs.RemoveVdev(ctx, id, req.GetDevice())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsPool(*updated), nil
}

func (s *Server) ListZfsDatasets(ctx context.Context, req *nasv1.ListZfsDatasetsRequest) (*nasv1.ListZfsDatasetsResponse, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, err := ParseSingleResourceID(patternZfsPool, req.GetParent())
	if err != nil {
		return nil, err
	}
	items, err := s.zfs.ListDatasets(ctx, poolID)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.ZfsDataset, 0, len(paged))
	for _, ds := range paged {
		out = append(out, toProtoZfsDataset(ds))
	}
	return &nasv1.ListZfsDatasetsResponse{
		ZfsDatasets:   out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetZfsDataset(ctx context.Context, req *nasv1.GetZfsDatasetRequest) (*nasv1.ZfsDataset, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, dsID, err := ParseChildResourceIDs(patternZfsDataset, req.GetName())
	if err != nil {
		return nil, err
	}
	ds, err := s.zfs.GetDataset(ctx, poolID, dsID)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsDataset(*ds), nil
}

func (s *Server) CreateZfsDataset(ctx context.Context, req *nasv1.CreateZfsDatasetRequest) (*nasv1.ZfsDataset, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, err := ParseSingleResourceID(patternZfsPool, req.GetParent())
	if err != nil {
		return nil, err
	}
	dsID := req.GetZfsDatasetId()
	in := req.GetZfsDataset()
	if dsID == "" && in != nil {
		parts := strings.Split(in.GetName(), "/")
		dsID = parts[len(parts)-1]
	}
	created, err := s.zfs.CreateDataset(ctx, domain.ZfsDataset{
		PoolID:           poolID,
		ID:               dsID,
		Mountpoint:       in.GetMountpoint(),
		QuotaBytes:       in.GetQuotaBytes(),
		Compression:      in.GetCompression(),
		Readonly:         in.GetReadonly(),
		Atime:            in.GetAtime(),
		Recordsize:       in.GetRecordsize(),
		Sync:             in.GetSync(),
		ReservationBytes: in.GetReservationBytes(),
		Dedup:            in.GetDedup(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsDataset(*created), nil
}

func (s *Server) UpdateZfsDataset(ctx context.Context, req *nasv1.UpdateZfsDatasetRequest) (*nasv1.ZfsDataset, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetZfsDataset()
	poolID, dsID, err := ParseChildResourceIDs(patternZfsDataset, in.GetName())
	if err != nil {
		return nil, err
	}
	if err := fieldmask.Validate(req.GetUpdateMask(), in); err != nil {
		return nil, ToGRPCError(domain.ErrInvalidArgument)
	}
	updated, err := s.zfs.UpdateDataset(ctx, domain.ZfsDataset{
		PoolID:           poolID,
		ID:               dsID,
		Mountpoint:       in.GetMountpoint(),
		QuotaBytes:       in.GetQuotaBytes(),
		Compression:      in.GetCompression(),
		Readonly:         in.GetReadonly(),
		Atime:            in.GetAtime(),
		Recordsize:       in.GetRecordsize(),
		Sync:             in.GetSync(),
		ReservationBytes: in.GetReservationBytes(),
		Dedup:            in.GetDedup(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsDataset(*updated), nil
}

func (s *Server) DeleteZfsDataset(ctx context.Context, req *nasv1.DeleteZfsDatasetRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, dsID, err := ParseChildResourceIDs(patternZfsDataset, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.zfs.DeleteDataset(ctx, poolID, dsID, req.GetRecursive()); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) SnapshotZfsDataset(ctx context.Context, req *nasv1.SnapshotZfsDatasetRequest) (*nasv1.ZfsDataset, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, dsID, err := ParseChildResourceIDs(patternZfsDataset, req.GetName())
	if err != nil {
		return nil, err
	}
	ds, err := s.zfs.SnapshotDataset(ctx, poolID, dsID, req.GetSnapshotName())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsDataset(*ds), nil
}

func (s *Server) ListZfsVolumes(ctx context.Context, req *nasv1.ListZfsVolumesRequest) (*nasv1.ListZfsVolumesResponse, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, err := ParseSingleResourceID(patternZfsPool, req.GetParent())
	if err != nil {
		return nil, err
	}
	items, err := s.zfs.ListVolumes(ctx, poolID)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.ZfsVolume, 0, len(paged))
	for _, v := range paged {
		out = append(out, toProtoZfsVolume(v))
	}
	return &nasv1.ListZfsVolumesResponse{
		ZfsVolumes:    out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetZfsVolume(ctx context.Context, req *nasv1.GetZfsVolumeRequest) (*nasv1.ZfsVolume, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, volID, err := ParseChildResourceIDs(patternZfsVolume, req.GetName())
	if err != nil {
		return nil, err
	}
	vol, err := s.zfs.GetVolume(ctx, poolID, volID)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsVolume(*vol), nil
}

func (s *Server) CreateZfsVolume(ctx context.Context, req *nasv1.CreateZfsVolumeRequest) (*nasv1.ZfsVolume, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, err := ParseSingleResourceID(patternZfsPool, req.GetParent())
	if err != nil {
		return nil, err
	}
	volID := req.GetZfsVolumeId()
	in := req.GetZfsVolume()
	created, err := s.zfs.CreateVolume(ctx, domain.ZfsVolume{
		PoolID:          poolID,
		ID:              volID,
		SizeBytes:       in.GetSizeBytes(),
		Volblocksize:    in.GetVolblocksize(),
		Compression:     in.GetCompression(),
		ThinProvisioned: in.GetThinProvisioned(),
		Sync:            in.GetSync(),
		Readonly:        in.GetReadonly(),
		Dedup:           in.GetDedup(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsVolume(*created), nil
}

func (s *Server) UpdateZfsVolume(ctx context.Context, req *nasv1.UpdateZfsVolumeRequest) (*nasv1.ZfsVolume, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetZfsVolume()
	poolID, volID, err := ParseChildResourceIDs(patternZfsVolume, in.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.zfs.UpdateVolume(ctx, domain.ZfsVolume{
		PoolID:          poolID,
		ID:              volID,
		SizeBytes:       in.GetSizeBytes(),
		Volblocksize:    in.GetVolblocksize(),
		Compression:     in.GetCompression(),
		ThinProvisioned: in.GetThinProvisioned(),
		Sync:            in.GetSync(),
		Readonly:        in.GetReadonly(),
		Dedup:           in.GetDedup(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoZfsVolume(*updated), nil
}

func (s *Server) DeleteZfsVolume(ctx context.Context, req *nasv1.DeleteZfsVolumeRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("zfs"); err != nil {
		return nil, ToGRPCError(err)
	}
	poolID, volID, err := ParseChildResourceIDs(patternZfsVolume, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.zfs.DeleteVolume(ctx, poolID, volID); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

// =============================================================================
// KVM Virtual Machines + noVNC
// =============================================================================

func (s *Server) ListVirtualMachines(ctx context.Context, req *nasv1.ListVirtualMachinesRequest) (*nasv1.ListVirtualMachinesResponse, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	vms, err := s.kvm.ListVMs(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(vms, func(i, j int) bool { return vms[i].ID < vms[j].ID })
	paged, nextToken, total, err := PaginateSlice(vms, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.VirtualMachine, 0, len(paged))
	for _, vm := range paged {
		out = append(out, toProtoVM(vm))
	}
	return &nasv1.ListVirtualMachinesResponse{
		VirtualMachines: out,
		NextPageToken:   nextToken,
		TotalSize:       total,
	}, nil
}

func (s *Server) GetVirtualMachine(ctx context.Context, req *nasv1.GetVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	vm, err := s.kvm.GetVM(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) CreateVirtualMachine(ctx context.Context, req *nasv1.CreateVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id := req.GetVirtualMachineId()
	in := req.GetVirtualMachine()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "virtualMachines/")
	}
	if id == "" {
		id = domain.GenerateNanosecondID()
	}

	var disks []domain.VirtualMachineDisk
	for i, d := range in.GetDisks() {
		vd := fromProtoVMDisk(d)
		if vd.ID == "" {
			vd.ID = domain.GenerateVMDiskName(id, i)
		}
		disks = append(disks, vd)
	}
	var ifaces []domain.VirtualMachineNetworkInterface
	for _, iface := range in.GetNetworkInterfaces() {
		ifaces = append(ifaces, fromProtoVMNetworkInterface(iface))
	}
	var pcis []domain.VirtualMachinePciDevice
	for _, p := range in.GetPciDevices() {
		pcis = append(pcis, domain.VirtualMachinePciDevice{
			HostAddress: p.GetHostAddress(),
			PCIE:        p.GetPcie(),
			PrimaryGPU:  p.GetPrimaryGpu(),
		})
	}
	var usbs []domain.VirtualMachineUsbDevice
	for _, u := range in.GetUsbDevices() {
		usbs = append(usbs, domain.VirtualMachineUsbDevice{
			HostBusPort:     u.GetHostBusPort(),
			VendorProductID: u.GetVendorProductId(),
		})
	}
	var cdroms []domain.VirtualMachineCdrom
	for _, c := range in.GetCdroms() {
		cdroms = append(cdroms, fromProtoVMCdrom(c))
	}

	created, err := s.kvm.CreateVM(ctx, domain.VirtualMachine{
		ID:                  id,
		VCPUs:               in.GetVcpus(),
		MemoryMiB:           in.GetMemoryMib(),
		DiskPath:            in.GetDiskPath(),
		DiskSizeGiB:         in.GetDiskSizeGib(),
		ISOImage:            in.GetIsoImage(),
		CdromIsoImage:       in.GetCdromIsoImage(),
		Cdroms:              cdroms,
		NetworkBridge:       in.GetNetworkBridge(),
		Autostart:           in.GetAutostart(),
		OSVariant:           in.GetOsVariant(),
		Description:         in.GetDescription(),
		Sockets:             in.GetSockets(),
		Cores:               in.GetCores(),
		CPUType:             in.GetCpuType(),
		CPUUnits:            in.GetCpuUnits(),
		CPULimit:            in.GetCpuLimit(),
		NUMA:                in.GetNuma(),
		BalloonMinMiB:       in.GetBalloonMinMib(),
		Hugepages:           in.GetHugepages(),
		MachineType:         in.GetMachineType(),
		BiosType:            in.GetBiosType(),
		TPMVersion:          in.GetTpmVersion(),
		SecureBoot:          in.GetSecureBoot(),
		Disks:               disks,
		NetworkIfaces:       ifaces,
		CloudInit:           fromProtoVMCloudInit(in.GetCloudInit()),
		PciDevices:          pcis,
		UsbDevices:          usbs,
		StartupDelaySeconds: in.GetStartupDelaySeconds(),
		BootOrder:           in.GetBootOrder(),
		WatchdogModel:       in.GetWatchdogModel(),
		WatchdogAction:      in.GetWatchdogAction(),
		DisplayType:         in.GetDisplayType(),
		IsTemplate:          in.GetIsTemplate(),
		QemuCommandlineArgs: in.GetQemuCommandlineArgs(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	out := toProtoVM(*created)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("kvm", "CREATE", out.GetName(), "Virtual machine created"))
	}
	return out, nil
}

func (s *Server) UpdateVirtualMachine(ctx context.Context, req *nasv1.UpdateVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetVirtualMachine()
	id, err := ParseSingleResourceID(patternVirtualMachine, in.GetName())
	if err != nil {
		return nil, err
	}

	var disks []domain.VirtualMachineDisk
	for _, d := range in.GetDisks() {
		disks = append(disks, fromProtoVMDisk(d))
	}
	var cdroms []domain.VirtualMachineCdrom
	for _, c := range in.GetCdroms() {
		cdroms = append(cdroms, fromProtoVMCdrom(c))
	}
	var ifaces []domain.VirtualMachineNetworkInterface
	for _, iface := range in.GetNetworkInterfaces() {
		ifaces = append(ifaces, fromProtoVMNetworkInterface(iface))
	}

	updated, err := s.kvm.UpdateVM(ctx, domain.VirtualMachine{
		ID:                  id,
		VCPUs:               in.GetVcpus(),
		MemoryMiB:           in.GetMemoryMib(),
		NetworkBridge:       in.GetNetworkBridge(),
		Autostart:           in.GetAutostart(),
		Description:         in.GetDescription(),
		Sockets:             in.GetSockets(),
		Cores:               in.GetCores(),
		CPUType:             in.GetCpuType(),
		NUMA:                in.GetNuma(),
		BalloonMinMiB:       in.GetBalloonMinMib(),
		Hugepages:           in.GetHugepages(),
		MachineType:         in.GetMachineType(),
		BiosType:            in.GetBiosType(),
		TPMVersion:          in.GetTpmVersion(),
		SecureBoot:          in.GetSecureBoot(),
		Disks:               disks,
		CdromIsoImage:       in.GetCdromIsoImage(),
		Cdroms:              cdroms,
		NetworkIfaces:       ifaces,
		CloudInit:           fromProtoVMCloudInit(in.GetCloudInit()),
		BootOrder:           in.GetBootOrder(),
		WatchdogModel:       in.GetWatchdogModel(),
		WatchdogAction:      in.GetWatchdogAction(),
		DisplayType:         in.GetDisplayType(),
		QemuCommandlineArgs: in.GetQemuCommandlineArgs(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*updated), nil
}

func (s *Server) DeleteVirtualMachine(ctx context.Context, req *nasv1.DeleteVirtualMachineRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.kvm.DeleteVM(ctx, id); err != nil {
		return nil, ToGRPCError(err)
	}
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("kvm", "DELETE", req.GetName(), "Virtual machine deleted"))
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) StartVirtualMachine(ctx context.Context, req *nasv1.StartVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[vm] start requested", "vm_id", id)
	vm, err := s.kvm.StartVM(ctx, id)
	if err != nil {
		slog.Error("[vm] start failed", "vm_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[vm] started successfully", "vm_id", id, "state", vm.State)
	return toProtoVM(*vm), nil
}

func (s *Server) StopVirtualMachine(ctx context.Context, req *nasv1.StopVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[vm] stop requested", "vm_id", id, "force", req.GetForce())
	vm, err := s.kvm.StopVM(ctx, id, req.GetForce())
	if err != nil {
		slog.Error("[vm] stop failed", "vm_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[vm] stopped successfully", "vm_id", id, "state", vm.State)
	return toProtoVM(*vm), nil
}

func (s *Server) RebootVirtualMachine(ctx context.Context, req *nasv1.RebootVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[vm] reboot requested", "vm_id", id, "force", req.GetForce())
	vm, err := s.kvm.RebootVM(ctx, id, req.GetForce())
	if err != nil {
		slog.Error("[vm] reboot failed", "vm_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[vm] rebooted successfully", "vm_id", id, "state", vm.State)
	return toProtoVM(*vm), nil
}

func (s *Server) OpenVirtualMachineConsole(ctx context.Context, req *nasv1.OpenVirtualMachineConsoleRequest) (*nasv1.VirtualMachineConsoleSession, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	sess, err := s.kvm.OpenConsole(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return &nasv1.VirtualMachineConsoleSession{
		VmName:       sess.VMName,
		Token:        sess.Token,
		WebsocketUrl: sess.WebsocketURL,
		VncPort:      sess.VNCPort,
		Resolution:   sess.Resolution,
		ExpiresAt:    sess.ExpiresAt,
	}, nil
}

func (s *Server) ResetVirtualMachine(ctx context.Context, req *nasv1.ResetVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	vm, err := s.kvm.ResetVM(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) PauseVirtualMachine(ctx context.Context, req *nasv1.PauseVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	vm, err := s.kvm.PauseVM(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) ResumeVirtualMachine(ctx context.Context, req *nasv1.ResumeVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	vm, err := s.kvm.ResumeVM(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) CloneVirtualMachine(ctx context.Context, req *nasv1.CloneVirtualMachineRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	newID := req.GetNewVirtualMachineId()
	if newID == "" {
		newID = domain.GenerateNanosecondID()
	}
	vm, err := s.kvm.CloneVM(ctx, id, newID, req.GetNewName(), req.GetTargetPool(), req.GetLinkedClone())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) AttachVirtualMachineMedia(ctx context.Context, req *nasv1.AttachVirtualMachineMediaRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	vm, err := s.kvm.AttachMedia(ctx, id, req.GetDeviceId(), req.GetIsoPath())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) EjectVirtualMachineMedia(ctx context.Context, req *nasv1.EjectVirtualMachineMediaRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternVirtualMachine, req.GetName())
	if err != nil {
		return nil, err
	}
	vm, err := s.kvm.EjectMedia(ctx, id, req.GetDeviceId())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) ListVirtualMachineSnapshots(ctx context.Context, req *nasv1.ListVirtualMachineSnapshotsRequest) (*nasv1.ListVirtualMachineSnapshotsResponse, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	vmID, err := ParseSingleResourceID(patternVirtualMachine, req.GetParent())
	if err != nil {
		return nil, err
	}
	snaps, err := s.kvm.ListSnapshots(ctx, vmID)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	paged, nextToken, total, err := PaginateSlice(snaps, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.VirtualMachineSnapshot, 0, len(paged))
	for _, snap := range paged {
		out = append(out, toProtoVMSnapshot(vmID, snap))
	}
	return &nasv1.ListVirtualMachineSnapshotsResponse{
		Snapshots:     out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) CreateVirtualMachineSnapshot(ctx context.Context, req *nasv1.CreateVirtualMachineSnapshotRequest) (*nasv1.VirtualMachineSnapshot, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	vmID, err := ParseSingleResourceID(patternVirtualMachine, req.GetParent())
	if err != nil {
		return nil, err
	}
	in := req.GetSnapshot()
	snapID := req.GetSnapshotId()
	if snapID == "" {
		snapID = domain.GenerateNanosecondID()
	}
	created, err := s.kvm.CreateSnapshot(ctx, vmID, domain.VirtualMachineSnapshot{
		SnapshotID:  snapID,
		Description: in.GetDescription(),
		IncludeRAM:  in.GetIncludeRam(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVMSnapshot(vmID, *created), nil
}

func (s *Server) RollbackVirtualMachineSnapshot(ctx context.Context, req *nasv1.RollbackVirtualMachineSnapshotRequest) (*nasv1.VirtualMachine, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	vmID, snapID, err := ParseChildResourceIDs(patternVirtualMachineSnapshot, req.GetName())
	if err != nil {
		return nil, err
	}
	vm, err := s.kvm.RollbackSnapshot(ctx, vmID, snapID)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoVM(*vm), nil
}

func (s *Server) DeleteVirtualMachineSnapshot(ctx context.Context, req *nasv1.DeleteVirtualMachineSnapshotRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("kvm"); err != nil {
		return nil, ToGRPCError(err)
	}
	vmID, snapID, err := ParseChildResourceIDs(patternVirtualMachineSnapshot, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.kvm.DeleteSnapshot(ctx, vmID, snapID); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

// =============================================================================
// Docker Containers
// =============================================================================

func (s *Server) ListDockerContainers(ctx context.Context, req *nasv1.ListDockerContainersRequest) (*nasv1.ListDockerContainersResponse, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	items, err := s.docker.ListContainers(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.DockerContainer, 0, len(paged))
	for _, c := range paged {
		out = append(out, toProtoDocker(c))
	}
	return &nasv1.ListDockerContainersResponse{
		DockerContainers: out,
		NextPageToken:    nextToken,
		TotalSize:        total,
	}, nil
}

func (s *Server) GetDockerContainer(ctx context.Context, req *nasv1.GetDockerContainerRequest) (*nasv1.DockerContainer, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	c, err := s.docker.GetContainer(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoDocker(*c), nil
}

func (s *Server) CreateDockerContainer(ctx context.Context, req *nasv1.CreateDockerContainerRequest) (*nasv1.DockerContainer, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id := req.GetDockerContainerId()
	in := req.GetDockerContainer()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "dockerContainers/")
	}
	if id == "" {
		id = domain.GenerateNanosecondID()
	}
	created, err := s.docker.CreateContainer(ctx, domain.DockerContainer{
		ID:             id,
		Image:          in.GetImage(),
		Ports:          in.GetPorts(),
		Volumes:        in.GetVolumes(),
		Environment:    in.GetEnvironment(),
		RestartPolicy:  in.GetRestartPolicy(),
		NetworkMode:    in.GetNetworkMode(),
		MemoryLimitMiB: in.GetMemoryLimitMib(),
		Command:        in.GetCommand(),
		Privileged:     in.GetPrivileged(),
		ComposeYAML:    in.GetComposeYaml(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoDocker(*created), nil
}

func (s *Server) UpdateDockerContainer(ctx context.Context, req *nasv1.UpdateDockerContainerRequest) (*nasv1.DockerContainer, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetDockerContainer()
	if in == nil {
		return nil, ToGRPCError(fmt.Errorf("%w: docker_container is required", domain.ErrInvalidArgument))
	}
	id, err := ParseSingleResourceID(patternDockerContainer, in.GetName())
	if err != nil {
		return nil, err
	}
	fields := req.GetUpdateMask().GetPaths()
	updated, err := s.docker.UpdateContainer(ctx, domain.DockerContainer{
		ID:             id,
		Image:          in.GetImage(),
		Ports:          in.GetPorts(),
		Volumes:        in.GetVolumes(),
		Environment:    in.GetEnvironment(),
		RestartPolicy:  in.GetRestartPolicy(),
		NetworkMode:    in.GetNetworkMode(),
		MemoryLimitMiB: in.GetMemoryLimitMib(),
		Command:        in.GetCommand(),
		Privileged:     in.GetPrivileged(),
		ComposeYAML:    in.GetComposeYaml(),
	}, fields)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoDocker(*updated), nil
}

func (s *Server) GetDockerContainerLogs(ctx context.Context, req *nasv1.GetDockerContainerLogsRequest) (*nasv1.GetDockerContainerLogsResponse, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	tail := int(req.GetTail())
	if tail <= 0 {
		tail = 100
	}
	logs, err := s.docker.GetContainerLogs(ctx, id, tail)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return &nasv1.GetDockerContainerLogsResponse{Logs: strings.ToValidUTF8(logs, "")}, nil
}

func (s *Server) DeleteDockerContainer(ctx context.Context, req *nasv1.DeleteDockerContainerRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.docker.DeleteContainer(ctx, id, req.GetForce()); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) StartDockerContainer(ctx context.Context, req *nasv1.StartDockerContainerRequest) (*nasv1.DockerContainer, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[docker] start container requested", "container_id", id)
	c, err := s.docker.StartContainer(ctx, id)
	if err != nil {
		slog.Error("[docker] start container failed", "container_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[docker] container started successfully", "container_id", id, "state", c.State)
	return toProtoDocker(*c), nil
}

func (s *Server) StopDockerContainer(ctx context.Context, req *nasv1.StopDockerContainerRequest) (*nasv1.DockerContainer, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[docker] stop container requested", "container_id", id)
	c, err := s.docker.StopContainer(ctx, id)
	if err != nil {
		slog.Error("[docker] stop container failed", "container_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[docker] container stopped successfully", "container_id", id, "state", c.State)
	return toProtoDocker(*c), nil
}

func (s *Server) RestartDockerContainer(ctx context.Context, req *nasv1.RestartDockerContainerRequest) (*nasv1.DockerContainer, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[docker] restart container requested", "container_id", id)
	c, err := s.docker.RestartContainer(ctx, id)
	if err != nil {
		slog.Error("[docker] restart container failed", "container_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[docker] container restarted successfully", "container_id", id, "state", c.State)
	return toProtoDocker(*c), nil
}

// =============================================================================
// Docker Apps (TrueNAS SCALE Compose Descriptors)
// =============================================================================

func dockerAppToProto(a *domain.DockerApp) *nasv1.DockerApp {
	if a == nil {
		return nil
	}
	var containers []*nasv1.DockerAppContainer
	for _, c := range a.Containers {
		containers = append(containers, &nasv1.DockerAppContainer{
			ContainerId: c.ID,
			Name:        c.Name,
			ServiceName: c.ServiceName,
			Image:       c.Image,
			State:       c.State,
			Status:      c.Status,
			CpuPercent:  c.CPUPercent,
			MemoryMib:   c.MemoryMiB,
			Ports:       c.Ports,
			CreatedAt:   c.CreatedAt.Format(time.RFC3339),
			NetRxBytes:  c.NetRxBytes,
			NetTxBytes:  c.NetTxBytes,
			NetRxRate:   c.NetRxRate,
			NetTxRate:   c.NetTxRate,
		})
	}
	var portals []*nasv1.DockerAppPortal
	for _, p := range a.Portals {
		portals = append(portals, &nasv1.DockerAppPortal{
			Name:     p.Name,
			Url:      p.URL,
			Port:     int32(p.Port),
			Protocol: p.Protocol,
			Path:     p.Path,
		})
	}
	return &nasv1.DockerApp{
		Name:            domain.DockerAppName(a.ID),
		AppId:           a.ID,
		Title:           a.Title,
		State:           a.State,
		StatusText:      a.StatusText,
		ComposeYaml:     a.ComposeYAML,
		ComposeFilePath: a.ComposeFilePath,
		Services:        a.Services,
		Containers:      containers,
		PortMappings:    a.PortMappings,
		Volumes:         a.Volumes,
		WebUiUrl:        a.WebUIURL,
		Portals:         portals,
		TotalCpuPercent: a.TotalCPUPercent,
		TotalMemoryMib:  a.TotalMemoryMiB,
		CreatedAt:       a.CreatedAt.Format(time.RFC3339),
		UpdatedAt:       a.UpdatedAt.Format(time.RFC3339),
		TotalNetRxBytes: a.TotalNetRxBytes,
		TotalNetTxBytes: a.TotalNetTxBytes,
		TotalNetRxRate:  a.TotalNetRxRate,
		TotalNetTxRate:  a.TotalNetTxRate,
		AutoStart:       a.AutoStart,
		CatalogAppId:    a.CatalogAppID,
		CatalogSource:   a.CatalogSource,
		CatalogVersion:  a.CatalogVersion,
		UpdateAvailable: a.UpdateAvailable,
		LatestVersion:   a.LatestVersion,
		LatestImage:     a.LatestImage,
		IconUrl:         a.IconURL,
	}
}

func (s *Server) ListDockerApps(ctx context.Context, req *nasv1.ListDockerAppsRequest) (*nasv1.ListDockerAppsResponse, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	items, err := s.dockerApp.ListApps(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.DockerApp, 0, len(paged))
	for _, a := range paged {
		out = append(out, dockerAppToProto(&a))
	}
	s.enrichDockerAppsWithCatalog(ctx, out, paged)
	return &nasv1.ListDockerAppsResponse{
		DockerApps:    out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetDockerApp(ctx context.Context, req *nasv1.GetDockerAppRequest) (*nasv1.DockerApp, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return nil, err
	}
	app, err := s.dockerApp.GetApp(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	protoApp := dockerAppToProto(app)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*app})
	return protoApp, nil
}

func (s *Server) CreateDockerApp(ctx context.Context, req *nasv1.CreateDockerAppRequest) (*nasv1.DockerApp, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id := req.GetDockerAppId()
	in := req.GetDockerApp()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "dockerApps/")
	}
	if id == "" {
		id = domain.GenerateNanosecondID()
	}
	if in == nil {
		return nil, status.Error(codes.InvalidArgument, "docker_app is required")
	}
	created, err := s.dockerApp.CreateApp(ctx, id, domain.DockerApp{
		ID:          id,
		Title:       in.GetTitle(),
		ComposeYAML: in.GetComposeYaml(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	protoApp := dockerAppToProto(created)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*created})
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("docker", "CREATE", protoApp.GetName(), "Docker app created"))
	}
	return protoApp, nil
}

func (s *Server) UpdateDockerApp(ctx context.Context, req *nasv1.UpdateDockerAppRequest) (*nasv1.DockerApp, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetDockerApp()
	if in == nil {
		return nil, status.Error(codes.InvalidArgument, "docker_app is required")
	}
	id, err := ParseSingleResourceID(patternDockerApp, in.GetName())
	if err != nil {
		return nil, err
	}
	var paths []string
	if mask := req.GetUpdateMask(); mask != nil {
		paths = mask.GetPaths()
	}
	updated, err := s.dockerApp.UpdateApp(ctx, domain.DockerApp{
		ID:          id,
		Title:       in.GetTitle(),
		ComposeYAML: in.GetComposeYaml(),
	}, paths)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	protoApp := dockerAppToProto(updated)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*updated})
	return protoApp, nil
}

func (s *Server) DeleteDockerApp(ctx context.Context, req *nasv1.DeleteDockerAppRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.dockerApp.DeleteApp(ctx, id, req.GetDeleteVolumes()); err != nil {
		return nil, ToGRPCError(err)
	}
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("docker", "DELETE", req.GetName(), "Docker app deleted"))
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) StartDockerApp(ctx context.Context, req *nasv1.StartDockerAppRequest) (*nasv1.DockerApp, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[app] start requested", "app_id", id)
	app, err := s.dockerApp.StartApp(ctx, id)
	if err != nil {
		slog.Error("[app] start failed", "app_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[app] started successfully", "app_id", id, "state", app.State)
	protoApp := dockerAppToProto(app)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*app})
	return protoApp, nil
}

func (s *Server) StopDockerApp(ctx context.Context, req *nasv1.StopDockerAppRequest) (*nasv1.DockerApp, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[app] stop requested", "app_id", id)
	app, err := s.dockerApp.StopApp(ctx, id)
	if err != nil {
		slog.Error("[app] stop failed", "app_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[app] stopped successfully", "app_id", id, "state", app.State)
	protoApp := dockerAppToProto(app)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*app})
	return protoApp, nil
}

func (s *Server) RestartDockerApp(ctx context.Context, req *nasv1.RestartDockerAppRequest) (*nasv1.DockerApp, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[app] restart requested", "app_id", id)
	app, err := s.dockerApp.RestartApp(ctx, id)
	if err != nil {
		slog.Error("[app] restart failed", "app_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[app] restarted successfully", "app_id", id, "state", app.State)
	protoApp := dockerAppToProto(app)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*app})
	return protoApp, nil
}

func (s *Server) catalogUpgradeTransform(ctx context.Context, id string) domain.DockerAppComposeTransform {
	// If the app is backed by a catalog entry with a newer version/image tag,
	// return a transform that updates pinned image references and x-nas-catalog-version
	// in memory so the upgrade can pull images first before mutating compose.yaml.
	currentApp, getErr := s.dockerApp.GetApp(ctx, id)
	if getErr != nil || currentApp == nil || currentApp.ComposeFilePath == "" {
		return nil
	}
	if strings.EqualFold(currentApp.State, "DEPLOYING") {
		return nil
	}
	protoCurrent := dockerAppToProto(currentApp)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoCurrent}, []domain.DockerApp{*currentApp})
	if !protoCurrent.UpdateAvailable || (protoCurrent.LatestImage == "" && protoCurrent.LatestVersion == "") {
		return nil
	}
	latestImage := protoCurrent.LatestImage
	latestVersion := protoCurrent.LatestVersion
	return func(composeYAML string) string {
		updated := applyCatalogUpgradeToComposeYAML(composeYAML, latestImage, latestVersion)
		if updated != composeYAML {
			slog.Info("[app] applying catalog upgrade to compose.yaml", "app_id", id, "latest_image", latestImage, "latest_version", latestVersion)
		}
		return updated
	}
}

func (s *Server) UpgradeDockerApp(ctx context.Context, req *nasv1.UpgradeDockerAppRequest) (*nasv1.DockerApp, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[app] upgrade requested", "app_id", id, "take_snapshot", req.GetTakeSnapshot())

	transform := s.catalogUpgradeTransform(ctx, id)

	app, err := s.dockerApp.UpgradeAppWithTransform(ctx, id, req.GetTakeSnapshot(), transform)
	if err != nil {
		slog.Error("[app] upgrade failed", "app_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[app] upgrade initiated successfully", "app_id", id, "state", app.State)
	protoApp := dockerAppToProto(app)
	s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*app})
	return protoApp, nil
}

func (s *Server) StreamUpgradeDockerApp(req *nasv1.UpgradeDockerAppRequest, stream nasv1.NasService_StreamUpgradeDockerAppServer) error {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return err
	}
	ctx := stream.Context()
	slog.Info("[app] streaming upgrade requested", "app_id", id, "take_snapshot", req.GetTakeSnapshot())

	// Send an immediate preparing event so the HTTP stream flushes headers right away
	// and never stalls while catalog metadata or ZFS snapshots are being prepared.
	_ = stream.Send(&nasv1.UpgradeDockerAppProgress{
		Stage:   "preparing",
		Message: "Checking catalog & preparing upgrade...",
		Percent: 1,
	})

	transform := s.catalogUpgradeTransform(ctx, id)

	var sentTerminal bool
	_, upgradeErr := s.dockerApp.UpgradeAppStream(ctx, id, req.GetTakeSnapshot(), transform, func(p domain.DockerAppUpgradeProgress) {
		msg := &nasv1.UpgradeDockerAppProgress{
			Stage:           p.Stage,
			Message:         p.Message,
			Percent:         int32(p.Percent),
			CurrentBytes:    p.CurrentBytes,
			TotalBytes:      p.TotalBytes,
			CurrentImage:    p.CurrentImage,
			CompletedImages: int32(p.CompletedImages),
			TotalImages:     int32(p.TotalImages),
			Done:            p.Done,
			Error:           p.Error,
		}
		if p.App != nil {
			protoApp := dockerAppToProto(p.App)
			s.enrichDockerAppsWithCatalog(ctx, []*nasv1.DockerApp{protoApp}, []domain.DockerApp{*p.App})
			msg.App = protoApp
		}
		if p.Done {
			sentTerminal = true
		}
		if sendErr := stream.Send(msg); sendErr != nil {
			slog.Debug("[app] upgrade stream send failed (client may have disconnected)", "app_id", id, "error", sendErr)
		}
	})

	if upgradeErr != nil {
		slog.Error("[app] streaming upgrade failed", "app_id", id, "error", upgradeErr)
		if !sentTerminal {
			_ = stream.Send(&nasv1.UpgradeDockerAppProgress{
				Stage:   "error",
				Message: upgradeErr.Error(),
				Percent: 0,
				Done:    true,
				Error:   upgradeErr.Error(),
			})
		}
		return nil
	}

	slog.Info("[app] streaming upgrade completed", "app_id", id)
	return nil
}

func parseImageRepoTag(image string) (repo, tag string) {
	image = strings.TrimSpace(image)
	if at := strings.Index(image, "@"); at != -1 {
		image = image[:at]
	}
	if idx := strings.LastIndex(image, ":"); idx != -1 {
		if slash := strings.LastIndex(image, "/"); idx > slash {
			return image[:idx], image[idx+1:]
		}
	}
	return image, "latest"
}

func isVersionLikeTag(tag string) bool {
	nums, _ := parseVersionNumbers(tag)
	return len(nums) > 0
}

func parseVersionNumbers(tag string) ([]int, string) {
	tag = strings.TrimSpace(strings.TrimPrefix(tag, "v"))
	if tag == "" || tag == "latest" || strings.HasPrefix(tag, "latest-") || strings.HasPrefix(tag, "sha-") {
		return nil, ""
	}
	var suffix string
	if idx := strings.IndexByte(tag, '-'); idx != -1 {
		suffix = tag[idx+1:]
		tag = tag[:idx]
	}
	parts := strings.Split(tag, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			return nil, ""
		}
		n := 0
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return nil, ""
			}
			n = n*10 + int(p[i]-'0')
		}
		nums = append(nums, n)
	}
	return nums, suffix
}

func isNewerVersionTag(installedTag, catalogTag string) bool {
	instNums, instSuffix := parseVersionNumbers(installedTag)
	catNums, catSuffix := parseVersionNumbers(catalogTag)
	if len(instNums) == 0 || len(catNums) == 0 {
		return false
	}
	if instSuffix != "" && catSuffix != "" && !strings.EqualFold(instSuffix, catSuffix) {
		return false
	}
	maxLen := len(instNums)
	if len(catNums) > maxLen {
		maxLen = len(catNums)
	}
	for i := 0; i < maxLen; i++ {
		var a, b int
		if i < len(instNums) {
			a = instNums[i]
		}
		if i < len(catNums) {
			b = catNums[i]
		}
		if b > a {
			return true
		}
		if b < a {
			return false
		}
	}
	return false
}

func extractComposeServiceImages(composeYAML string) []string {
	var images []string
	seen := make(map[string]bool)
	// Match both YAML `image: ...` and JSON `"image": "..."`
	for _, line := range strings.Split(composeYAML, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "image:") {
			img := strings.TrimSpace(strings.TrimPrefix(trimmed, "image:"))
			img = strings.Trim(img, `"'`)
			if img != "" && !seen[img] {
				seen[img] = true
				images = append(images, img)
			}
		}
	}
	// Also scan JSON-formatted compose files for `"image": "..."`
	search := composeYAML
	for {
		idx := strings.Index(search, `"image":`)
		if idx == -1 {
			break
		}
		search = search[idx+len(`"image":`):]
		q1 := strings.Index(search, `"`)
		if q1 == -1 {
			break
		}
		rest := search[q1+1:]
		q2 := strings.Index(rest, `"`)
		if q2 == -1 {
			break
		}
		img := strings.TrimSpace(rest[:q2])
		if img != "" && !seen[img] {
			seen[img] = true
			images = append(images, img)
		}
		search = rest[q2+1:]
	}
	return images
}

func applyCatalogUpgradeToComposeYAML(composeYAML, latestImage, latestVersion string) string {
	res := composeYAML
	if latestImage != "" {
		targetRepo, targetTag := parseImageRepoTag(latestImage)
		if targetRepo != "" && targetTag != "" {
			for _, img := range extractComposeServiceImages(composeYAML) {
				cRepo, _ := parseImageRepoTag(img)
				if cRepo == targetRepo && img != latestImage {
					res = strings.ReplaceAll(res, img, latestImage)
				}
			}
		}
	}
	if latestVersion != "" && strings.Contains(res, "x-nas-catalog-version:") {
		lines := strings.Split(res, "\n")
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "x-nas-catalog-version:") {
				lines[i] = fmt.Sprintf(`x-nas-catalog-version: "%s"`, latestVersion)
			}
		}
		res = strings.Join(lines, "\n")
	}
	return res
}

func catalogEntryPriority(ca domain.CatalogApp, isSuffix bool) int {
	score := 50
	switch strings.ToLower(ca.Train) {
	case "stable":
		score = 100
	case "community":
		score = 90
	case "casaos":
		score = 80
	case "dokploy":
		score = 70
	}
	if isSuffix {
		score -= 40
	}
	return score
}

func (s *Server) enrichDockerAppsWithCatalog(ctx context.Context, protoApps []*nasv1.DockerApp, domainApps []domain.DockerApp) {
	if s.catalog == nil || len(protoApps) == 0 {
		return
	}
	catApps, err := s.catalog.ListApps(ctx, "", "", "")
	if err != nil || len(catApps) == 0 {
		return
	}
	byTrainAndID := make(map[string]domain.CatalogApp, len(catApps))
	byID := make(map[string]domain.CatalogApp, len(catApps))
	byIDScore := make(map[string]int, len(catApps))
	byTitle := make(map[string]domain.CatalogApp, len(catApps))
	byTitleScore := make(map[string]int, len(catApps))
	for _, ca := range catApps {
		if ca.AppID != "" {
			if ca.Train != "" {
				byTrainAndID[strings.ToLower(ca.Train+"/"+ca.AppID)] = ca
			}
			key := strings.ToLower(ca.AppID)
			p := catalogEntryPriority(ca, false)
			if p >= byIDScore[key] {
				byID[key] = ca
				byIDScore[key] = p
			}
			if idx := strings.LastIndex(ca.AppID, "."); idx != -1 {
				shortKey := strings.ToLower(ca.AppID[idx+1:])
				sp := catalogEntryPriority(ca, true)
				if sp >= byIDScore[shortKey] {
					byID[shortKey] = ca
					byIDScore[shortKey] = sp
				}
			}
		}
		if ca.Title != "" {
			tKey := strings.ToLower(ca.Title)
			tp := catalogEntryPriority(ca, false)
			if tp >= byTitleScore[tKey] {
				byTitle[tKey] = ca
				byTitleScore[tKey] = tp
			}
		}
	}

	for i, pa := range protoApps {
		var da *domain.DockerApp
		if i < len(domainApps) {
			da = &domainApps[i]
		}
		s.enrichSingleDockerApp(pa, da, byTrainAndID, byID, byTitle)
	}
}

func (s *Server) enrichSingleDockerApp(pa *nasv1.DockerApp, da *domain.DockerApp, byTrainAndID, byID, byTitle map[string]domain.CatalogApp) {
	if pa == nil {
		return
	}
	var ca domain.CatalogApp
	var ok bool
	if pa.CatalogSource != "" && pa.CatalogAppId != "" {
		ca, ok = byTrainAndID[strings.ToLower(pa.CatalogSource+"/"+pa.CatalogAppId)]
	}
	if !ok && pa.CatalogSource != "" && pa.AppId != "" {
		ca, ok = byTrainAndID[strings.ToLower(pa.CatalogSource+"/"+pa.AppId)]
	}
	if !ok && pa.CatalogAppId != "" {
		ca, ok = byID[strings.ToLower(pa.CatalogAppId)]
	}
	if !ok {
		ca, ok = byID[strings.ToLower(pa.AppId)]
	}
	if !ok {
		ca, ok = byTitle[strings.ToLower(pa.Title)]
	}
	if !ok {
		return
	}

	if pa.CatalogAppId == "" {
		pa.CatalogAppId = ca.AppID
	}
	if pa.CatalogSource == "" {
		pa.CatalogSource = ca.Train
	}
	catVer := ca.AppVersion
	if catVer == "" {
		catVer = ca.Version
	}
	if catVer != "" {
		pa.LatestVersion = catVer
	}
	if ca.ContainerImage != "" {
		pa.LatestImage = ca.ContainerImage
	}
	if pa.IconUrl == "" && ca.IconURL != "" {
		pa.IconUrl = ca.IconURL
	}

	if da != nil {
		var candidateImages []string
		seenImg := make(map[string]bool)
		for _, img := range extractComposeServiceImages(da.ComposeYAML) {
			if !seenImg[img] {
				seenImg[img] = true
				candidateImages = append(candidateImages, img)
			}
		}
		if len(candidateImages) == 0 {
			for _, c := range da.Containers {
				if c.Image != "" && !seenImg[c.Image] {
					seenImg[c.Image] = true
					candidateImages = append(candidateImages, c.Image)
				}
			}
		}

		if ca.AppVersion != "" && isVersionLikeTag(ca.AppVersion) {
			appSlug := strings.ToLower(pa.AppId)
			for _, img := range candidateImages {
				cRepo, cTag := parseImageRepoTag(img)
				if strings.Contains(cRepo, "container-utils") || strings.Contains(cRepo, "postgres-upgrade") {
					continue
				}
				if len(candidateImages) > 1 && appSlug != "" && !strings.Contains(strings.ToLower(cRepo), appSlug) {
					continue
				}
				if !isVersionLikeTag(cTag) {
					continue
				}
				newTag := ca.AppVersion
				if strings.HasPrefix(cTag, "v") && !strings.HasPrefix(newTag, "v") {
					newTag = "v" + newTag
				} else if !strings.HasPrefix(cTag, "v") && strings.HasPrefix(newTag, "v") {
					newTag = strings.TrimPrefix(newTag, "v")
				}
				pa.LatestImage = cRepo + ":" + newTag
				pa.LatestVersion = ca.AppVersion
				if isNewerVersionTag(cTag, ca.AppVersion) {
					pa.UpdateAvailable = true
					if pa.CatalogVersion == "" {
						pa.CatalogVersion = cTag
					}
					return
				}
				// Image tag is already >= ca.AppVersion
				if pa.CatalogVersion == "" {
					pa.CatalogVersion = cTag
				}
				return
			}
		}
	}

	if pa.CatalogVersion != "" && catVer != "" && isNewerVersionTag(pa.CatalogVersion, catVer) {
		pa.UpdateAvailable = true
	}
}

func (s *Server) GetDockerAppLogs(ctx context.Context, req *nasv1.GetDockerAppLogsRequest) (*nasv1.GetDockerAppLogsResponse, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternDockerApp, req.GetName())
	if err != nil {
		return nil, err
	}
	tail := int(req.GetTail())
	if tail <= 0 {
		tail = 100
	}
	logs, err := s.dockerApp.GetAppLogs(ctx, id, tail, req.GetServiceName())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	validLogs := strings.ToValidUTF8(logs, "")
	lineCount := int32(len(strings.Split(strings.TrimSpace(validLogs), "\n")))
	if validLogs == "" {
		lineCount = 0
	}
	return &nasv1.GetDockerAppLogsResponse{
		Logs:      validLogs,
		LineCount: lineCount,
	}, nil
}

func (s *Server) ListDockerNetworks(ctx context.Context, _ *nasv1.ListDockerNetworksRequest) (*nasv1.ListDockerNetworksResponse, error) {
	if err := s.prereq.RequireModule("docker"); err != nil {
		return nil, ToGRPCError(err)
	}
	nets, err := s.dockerApp.ListNetworks(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	var pbNets []*nasv1.DockerNetwork
	for _, n := range nets {
		pbNets = append(pbNets, &nasv1.DockerNetwork{
			Id:          n.ID,
			Name:        n.Name,
			Driver:      n.Driver,
			Scope:       n.Scope,
			Internal:    n.Internal,
			Attachable:  n.Attachable,
			IpamSubnets: n.IPAMSubnets,
		})
	}
	return &nasv1.ListDockerNetworksResponse{Networks: pbNets}, nil
}

// =============================================================================
// Docker Storage Pool Configuration & Host Filesystem Browser
// =============================================================================

func (s *Server) GetDockerConfig(ctx context.Context, _ *nasv1.GetDockerConfigRequest) (*nasv1.DockerConfig, error) {
	if s.dockerApp == nil {
		return nil, status.Error(codes.Unavailable, "docker app service unavailable")
	}
	cfg, err := s.dockerApp.GetDockerConfig(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return &nasv1.DockerConfig{
		Dataset:           cfg.Dataset,
		Pool:              cfg.Pool,
		Mountpoint:        cfg.Mountpoint,
		AppdataPath:       cfg.AppdataPath,
		DockerDataRoot:    cfg.DockerDataRoot,
		AvailableDatasets: cfg.AvailableDatasets,
		AvailablePools:    cfg.AvailablePools,
		DatasetSelected:   cfg.DatasetSelected,
		AppdataDataset:    cfg.AppdataPath,
		PoolSelected:      cfg.DatasetSelected,
	}, nil
}

func (s *Server) UpdateDockerConfig(ctx context.Context, req *nasv1.UpdateDockerConfigRequest) (*nasv1.DockerConfig, error) {
	if s.dockerApp == nil {
		return nil, status.Error(codes.Unavailable, "docker app service unavailable")
	}
	if req == nil || req.GetDockerConfig() == nil {
		return nil, status.Error(codes.InvalidArgument, "docker_config is required")
	}

	input := domain.DockerConfig{
		Dataset: req.GetDockerConfig().GetDataset(),
		Pool:    req.GetDockerConfig().GetPool(),
	}

	updated, err := s.dockerApp.UpdateDockerConfig(ctx, input)
	if err != nil {
		return nil, ToGRPCError(err)
	}

	if s.catalog != nil {
		s.catalog.SetAppsPool(updated.Pool)
		s.catalog.SetAppdataPath(updated.AppdataPath)
	}

	return &nasv1.DockerConfig{
		Dataset:           updated.Dataset,
		Pool:              updated.Pool,
		Mountpoint:        updated.Mountpoint,
		AppdataPath:       updated.AppdataPath,
		DockerDataRoot:    updated.DockerDataRoot,
		AvailableDatasets: updated.AvailableDatasets,
		AvailablePools:    updated.AvailablePools,
		DatasetSelected:   updated.DatasetSelected,
		AppdataDataset:    updated.AppdataPath,
		PoolSelected:      updated.DatasetSelected,
	}, nil
}

func (s *Server) CheckHostPort(ctx context.Context, req *nasv1.CheckHostPortRequest) (*nasv1.CheckHostPortResponse, error) {
	if s.dockerApp == nil {
		return nil, status.Error(codes.Unavailable, "docker app service unavailable")
	}
	st, err := s.dockerApp.CheckHostPort(ctx, int(req.GetPort()), req.GetProtocol(), req.GetExcludeAppId())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return &nasv1.CheckHostPortResponse{
		Port:      int32(st.Port),
		Protocol:  st.Protocol,
		Available: st.Available,
		InUseBy:   st.InUseBy,
	}, nil
}

func (s *Server) CheckHostPorts(ctx context.Context, req *nasv1.CheckHostPortsRequest) (*nasv1.CheckHostPortsResponse, error) {
	if s.dockerApp == nil {
		return nil, status.Error(codes.Unavailable, "docker app service unavailable")
	}
	intPorts := make([]int, 0, len(req.GetPorts()))
	for _, p := range req.GetPorts() {
		intPorts = append(intPorts, int(p))
	}
	statuses, err := s.dockerApp.CheckHostPorts(ctx, intPorts, req.GetProtocol(), req.GetExcludeAppId())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	out := make([]*nasv1.HostPortStatus, 0, len(statuses))
	for _, st := range statuses {
		out = append(out, &nasv1.HostPortStatus{
			Port:      int32(st.Port),
			Protocol:  st.Protocol,
			Available: st.Available,
			InUseBy:   st.InUseBy,
		})
	}
	return &nasv1.CheckHostPortsResponse{
		Ports: out,
	}, nil
}

func (s *Server) ListFileSystemDirectories(ctx context.Context, req *nasv1.ListFileSystemDirectoriesRequest) (*nasv1.ListFileSystemDirectoriesResponse, error) {
	if s.dockerApp == nil {
		return nil, status.Error(codes.Unavailable, "docker app service unavailable")
	}
	path := ""
	if req != nil {
		path = req.GetPath()
	}
	res, err := s.dockerApp.ListFileSystemDirectories(ctx, path)
	if err != nil {
		return nil, ToGRPCError(err)
	}

	pbEntries := make([]*nasv1.DirectoryEntry, 0, len(res.Entries))
	for _, e := range res.Entries {
		pbEntries = append(pbEntries, &nasv1.DirectoryEntry{
			Name:  e.Name,
			Path:  e.Path,
			IsDir: e.IsDir,
		})
	}

	return &nasv1.ListFileSystemDirectoriesResponse{
		CurrentPath: res.CurrentPath,
		ParentPath:  res.ParentPath,
		Entries:     pbEntries,
	}, nil
}

// =============================================================================
// LXC Containers
// =============================================================================

func (s *Server) ListLxcContainers(ctx context.Context, req *nasv1.ListLxcContainersRequest) (*nasv1.ListLxcContainersResponse, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	items, err := s.lxc.ListContainers(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.LxcContainer, 0, len(paged))
	for _, c := range paged {
		out = append(out, toProtoLxc(c))
	}
	s.enrichLxcContainersWithCatalog(ctx, out)
	return &nasv1.ListLxcContainersResponse{
		LxcContainers: out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetLxcContainer(ctx context.Context, req *nasv1.GetLxcContainerRequest) (*nasv1.LxcContainer, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternLxcContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	c, err := s.lxc.GetContainer(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	protoC := toProtoLxc(*c)
	s.enrichLxcContainersWithCatalog(ctx, []*nasv1.LxcContainer{protoC})
	return protoC, nil
}

func (s *Server) CreateLxcContainer(ctx context.Context, req *nasv1.CreateLxcContainerRequest) (*nasv1.LxcContainer, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id := req.GetLxcContainerId()
	in := req.GetLxcContainer()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "lxcContainers/")
	}
	if id == "" {
		id = domain.GenerateNanosecondID()
	}
	var mountPoints []domain.LxcMountPoint
	for _, mp := range in.GetMountPoints() {
		if mp != nil {
			mountPoints = append(mountPoints, domain.LxcMountPoint{
				HostPath:      mp.GetHostPath(),
				ContainerPath: mp.GetContainerPath(),
				ReadOnly:      mp.GetReadOnly(),
			})
		}
	}
	created, err := s.lxc.CreateContainer(ctx, domain.LxcContainer{
		ID:              id,
		ContainerName:   in.GetContainerName(),
		Distribution:    in.GetDistribution(),
		Release:         in.GetRelease(),
		Architecture:    in.GetArchitecture(),
		Autostart:       in.GetAutostart(),
		Unprivileged:    in.GetUnprivileged(),
		RootfsPath:      in.GetRootfsPath(),
		MemoryLimitMiB:  in.GetMemoryLimitMib(),
		CPUCores:        in.GetCpuCores(),
		TemplateArchive: in.GetTemplateArchive(),
		MountPoints:     mountPoints,
		GpuEnabled:      in.GetGpuEnabled(),
		Description:     in.GetDescription(),
		NetworkBridge:   in.GetNetworkBridge(),
		InstallRecipe:       in.GetInstallRecipe(),
		InstallScriptURL:    in.GetInstallScriptUrl(),
		TemplateDownloadURL: in.GetTemplateDownloadUrl(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoLxc(*created), nil
}

func (s *Server) UpdateLxcContainer(ctx context.Context, req *nasv1.UpdateLxcContainerRequest) (*nasv1.LxcContainer, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetLxcContainer()
	if in == nil {
		return nil, ToGRPCError(fmt.Errorf("%w: lxc_container is required", domain.ErrInvalidArgument))
	}
	id, err := ParseSingleResourceID(patternLxcContainer, in.GetName())
	if err != nil {
		return nil, err
	}
	fields := req.GetUpdateMask().GetPaths()
	var mountPoints []domain.LxcMountPoint
	for _, mp := range in.GetMountPoints() {
		if mp != nil {
			mountPoints = append(mountPoints, domain.LxcMountPoint{
				HostPath:      mp.GetHostPath(),
				ContainerPath: mp.GetContainerPath(),
				ReadOnly:      mp.GetReadOnly(),
			})
		}
	}
	updated, err := s.lxc.UpdateContainer(ctx, domain.LxcContainer{
		ID:              id,
		ContainerName:   in.GetContainerName(),
		Autostart:       in.GetAutostart(),
		Unprivileged:    in.GetUnprivileged(),
		RootfsPath:      in.GetRootfsPath(),
		MemoryLimitMiB:  in.GetMemoryLimitMib(),
		CPUCores:        in.GetCpuCores(),
		MountPoints:     mountPoints,
		GpuEnabled:      in.GetGpuEnabled(),
		Description:     in.GetDescription(),
		NetworkBridge:   in.GetNetworkBridge(),
	}, fields)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoLxc(*updated), nil
}

func (s *Server) DeleteLxcContainer(ctx context.Context, req *nasv1.DeleteLxcContainerRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternLxcContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.lxc.DeleteContainer(ctx, id, req.GetForce()); err != nil {
		return nil, ToGRPCError(err)
	}
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("lxc", "DELETE", req.GetName(), "LXC container deleted"))
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) StartLxcContainer(ctx context.Context, req *nasv1.StartLxcContainerRequest) (*nasv1.LxcContainer, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternLxcContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[lxc] start container requested", "container_id", id)
	c, err := s.lxc.StartContainer(ctx, id)
	if err != nil {
		slog.Error("[lxc] start container failed", "container_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[lxc] container started successfully", "container_id", id, "state", c.State, "ipv4", c.IPv4Address)
	out := toProtoLxc(*c)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("lxc", "START", out.GetName(), "LXC container started"))
	}
	return out, nil
}

func (s *Server) StopLxcContainer(ctx context.Context, req *nasv1.StopLxcContainerRequest) (*nasv1.LxcContainer, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternLxcContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[lxc] stop container requested", "container_id", id)
	c, err := s.lxc.StopContainer(ctx, id)
	if err != nil {
		slog.Error("[lxc] stop container failed", "container_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[lxc] container stopped successfully", "container_id", id, "state", c.State)
	out := toProtoLxc(*c)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("lxc", "STOP", out.GetName(), "LXC container stopped"))
	}
	return out, nil
}

func (s *Server) RestartLxcContainer(ctx context.Context, req *nasv1.RestartLxcContainerRequest) (*nasv1.LxcContainer, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternLxcContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[lxc] restart container requested", "container_id", id)
	c, err := s.lxc.RestartContainer(ctx, id)
	if err != nil {
		slog.Error("[lxc] restart container failed", "container_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[lxc] container restarted successfully", "container_id", id, "state", c.State)
	out := toProtoLxc(*c)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("lxc", "RESTART", out.GetName(), "LXC container restarted"))
	}
	return out, nil
}

func (s *Server) FreezeLxcContainer(ctx context.Context, req *nasv1.FreezeLxcContainerRequest) (*nasv1.LxcContainer, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternLxcContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	slog.Info("[lxc] freeze container requested", "container_id", id)
	c, err := s.lxc.FreezeContainer(ctx, id)
	if err != nil {
		slog.Error("[lxc] freeze container failed", "container_id", id, "error", err)
		return nil, ToGRPCError(err)
	}
	slog.Info("[lxc] container frozen successfully", "container_id", id, "state", c.State)
	out := toProtoLxc(*c)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("lxc", "FREEZE", out.GetName(), "LXC container frozen"))
	}
	return out, nil
}

func (s *Server) GetLxcContainerLogs(ctx context.Context, req *nasv1.GetLxcContainerLogsRequest) (*nasv1.GetLxcContainerLogsResponse, error) {
	if err := s.prereq.RequireModule("lxc"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternLxcContainer, req.GetName())
	if err != nil {
		return nil, err
	}
	tail := int(req.GetTail())
	if tail <= 0 {
		tail = 100
	}
	logs, err := s.lxc.GetContainerLogs(ctx, id, tail)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	lineCount := int32(len(strings.Split(logs, "\n")))
	return &nasv1.GetLxcContainerLogsResponse{
		Logs:      strings.ToValidUTF8(logs, ""),
		LineCount: lineCount,
	}, nil
}

func (s *Server) enrichLxcContainersWithCatalog(ctx context.Context, protoContainers []*nasv1.LxcContainer) {
	if len(protoContainers) == 0 {
		return
	}
	var catItems []domain.LxcCatalogItem
	if s.lxcCatalog != nil {
		if items, err := s.lxcCatalog.ListItems(ctx, "", "", ""); err == nil {
			catItems = items
		}
	}
	byID := make(map[string]string)
	byTitle := make(map[string]string)
	for _, it := range catItems {
		if it.IconURL != "" {
			if it.ID != "" {
				byID[strings.ToLower(it.ID)] = it.IconURL
			}
			if it.Title != "" {
				byTitle[strings.ToLower(it.Title)] = it.IconURL
			}
		}
	}

	distroIcons := map[string]string{
		"debian":    "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/debian.png",
		"ubuntu":    "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/ubuntu.png",
		"alpine":    "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/alpine-linux.png",
		"arch":      "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/arch-linux.png",
		"archlinux": "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/arch-linux.png",
		"fedora":    "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/fedora.png",
		"rocky":     "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/rocky-linux.png",
		"almalinux": "https://raw.githubusercontent.com/walkxcode/dashboard-icons/main/png/almalinux.png",
	}

	for _, pc := range protoContainers {
		if pc == nil || pc.IconUrl != "" {
			continue
		}
		cName := strings.ToLower(pc.ContainerName)
		cleanID := strings.ToLower(strings.TrimPrefix(pc.Name, "lxcContainers/"))
		if icon, ok := byID[cName]; ok {
			pc.IconUrl = icon
			continue
		}
		if icon, ok := byID[cleanID]; ok {
			pc.IconUrl = icon
			continue
		}
		if icon, ok := byTitle[cName]; ok {
			pc.IconUrl = icon
			continue
		}
		if pc.InstallRecipe != "" {
			rKey := strings.ToLower(pc.InstallRecipe)
			if icon, ok := byID[rKey]; ok {
				pc.IconUrl = icon
				continue
			}
		}
		if dIcon, ok := distroIcons[strings.ToLower(pc.Distribution)]; ok {
			pc.IconUrl = dIcon
		}
	}
}

// =============================================================================
// CIFS & WebDAV Shares
// =============================================================================

func (s *Server) authenticateCaller(ctx context.Context) *domain.User {
	if s.identity == nil {
		return nil
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		authVals := md.Get("authorization")
		if len(authVals) > 0 {
			u, err := s.identity.VerifyToken(ctx, authVals[0])
			if err == nil {
				return u
			}
		}
	}
	return nil
}

func isCallerAuthorizedForCifsShare(caller *domain.User, sh domain.CifsShare) bool {
	if caller == nil {
		return false
	}
	if caller.IsAdmin {
		return true
	}
	for _, u := range sh.ValidUsers {
		if u == caller.Username {
			return true
		}
	}
	for _, g := range sh.ValidGroups {
		grp := strings.TrimPrefix(g, "@")
		if grp == caller.PrimaryGroup {
			return true
		}
		for _, sg := range caller.SupplementaryGroups {
			if grp == sg {
				return true
			}
		}
	}
	return false
}

func (s *Server) ListCifsShares(ctx context.Context, req *nasv1.ListCifsSharesRequest) (*nasv1.ListCifsSharesResponse, error) {
	if err := s.prereq.RequireModule("cifs"); err != nil {
		return nil, ToGRPCError(err)
	}
	items, err := s.share.ListCifsShares(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}

	caller := s.authenticateCaller(ctx)

	filtered := make([]domain.CifsShare, 0, len(items))
	for _, sh := range items {
		// SMB shares that are hidden and have a specific user should not be listed outside that user
		if !sh.Browseable {
			hasSpecificUsers := len(sh.ValidUsers) > 0 || len(sh.ValidGroups) > 0
			if hasSpecificUsers && !isCallerAuthorizedForCifsShare(caller, sh) {
				continue
			}
		}
		filtered = append(filtered, sh)
	}
	items = filtered

	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.CifsShare, 0, len(paged))
	for _, sh := range paged {
		out = append(out, toProtoCifs(sh))
	}
	return &nasv1.ListCifsSharesResponse{
		CifsShares:    out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetCifsShare(ctx context.Context, req *nasv1.GetCifsShareRequest) (*nasv1.CifsShare, error) {
	if err := s.prereq.RequireModule("cifs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternCifsShare, req.GetName())
	if err != nil {
		return nil, err
	}
	sh, err := s.share.GetCifsShare(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}

	// SMB shares that are hidden and have a specific user should not be accessible/listed outside that user
	if !sh.Browseable {
		hasSpecificUsers := len(sh.ValidUsers) > 0 || len(sh.ValidGroups) > 0
		if hasSpecificUsers {
			caller := s.authenticateCaller(ctx)
			if !isCallerAuthorizedForCifsShare(caller, *sh) {
				return nil, ToGRPCError(domain.ErrNotFound)
			}
		}
	}

	return toProtoCifs(*sh), nil
}

func (s *Server) CreateCifsShare(ctx context.Context, req *nasv1.CreateCifsShareRequest) (*nasv1.CifsShare, error) {
	if err := s.prereq.RequireModule("cifs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id := req.GetCifsShareId()
	in := req.GetCifsShare()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "cifsShares/")
	}
	created, err := s.share.CreateCifsShare(ctx, domain.CifsShare{
		ID:                 id,
		Path:               in.GetPath(),
		Comment:            in.GetComment(),
		ReadOnly:           in.GetReadOnly(),
		GuestOk:            in.GetGuestOk(),
		Browseable:         in.GetBrowseable(),
		ValidUsers:         in.GetValidUsers(),
		ValidGroups:        in.GetValidGroups(),
		CreateMask:         in.GetCreateMask(),
		DirectoryMask:      in.GetDirectoryMask(),
		Enabled:            in.GetEnabled(),
		ReadList:           in.GetReadList(),
		WriteList:          in.GetWriteList(),
		ForceUser:          in.GetForceUser(),
		ForceGroup:         in.GetForceGroup(),
		GuestAccount:       in.GetGuestAccount(),
		GuestOnly:          in.GetGuestOnly(),
		ForceCreateMode:    in.GetForceCreateMode(),
		ForceDirectoryMode: in.GetForceDirectoryMode(),
		ShadowCopy:         in.GetShadowCopy(),
		RecycleBin:         in.GetRecycleBin(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoCifs(*created), nil
}

func (s *Server) UpdateCifsShare(ctx context.Context, req *nasv1.UpdateCifsShareRequest) (*nasv1.CifsShare, error) {
	if err := s.prereq.RequireModule("cifs"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetCifsShare()
	id, err := ParseSingleResourceID(patternCifsShare, in.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.share.UpdateCifsShare(ctx, domain.CifsShare{
		ID:                 id,
		Path:               in.GetPath(),
		Comment:            in.GetComment(),
		ReadOnly:           in.GetReadOnly(),
		GuestOk:            in.GetGuestOk(),
		Browseable:         in.GetBrowseable(),
		ValidUsers:         in.GetValidUsers(),
		ValidGroups:        in.GetValidGroups(),
		CreateMask:         in.GetCreateMask(),
		DirectoryMask:      in.GetDirectoryMask(),
		Enabled:            in.GetEnabled(),
		ReadList:           in.GetReadList(),
		WriteList:          in.GetWriteList(),
		ForceUser:          in.GetForceUser(),
		ForceGroup:         in.GetForceGroup(),
		GuestAccount:       in.GetGuestAccount(),
		GuestOnly:          in.GetGuestOnly(),
		ForceCreateMode:    in.GetForceCreateMode(),
		ForceDirectoryMode: in.GetForceDirectoryMode(),
		ShadowCopy:         in.GetShadowCopy(),
		RecycleBin:         in.GetRecycleBin(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoCifs(*updated), nil
}

func (s *Server) DeleteCifsShare(ctx context.Context, req *nasv1.DeleteCifsShareRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("cifs"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternCifsShare, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.share.DeleteCifsShare(ctx, id); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) GetCifsGlobalConfig(ctx context.Context, req *nasv1.GetCifsGlobalConfigRequest) (*nasv1.CifsGlobalConfig, error) {
	if err := s.prereq.RequireModule("cifs"); err != nil {
		return nil, ToGRPCError(err)
	}
	cfg, err := s.share.GetCifsGlobalConfig(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoCifsGlobal(*cfg), nil
}

func (s *Server) UpdateCifsGlobalConfig(ctx context.Context, req *nasv1.UpdateCifsGlobalConfigRequest) (*nasv1.CifsGlobalConfig, error) {
	if err := s.prereq.RequireModule("cifs"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetGlobalConfig()
	if in == nil {
		return nil, ToGRPCError(fmt.Errorf("%w: global_config required", domain.ErrInvalidArgument))
	}
	cfg, err := s.share.UpdateCifsGlobalConfig(ctx, domain.CifsGlobalConfig{
		Workgroup:      in.GetWorkgroup(),
		ServerString:   in.GetServerString(),
		Security:       in.GetSecurity(),
		MapToGuest:     in.GetMapToGuest(),
		GuestAccount:   in.GetGuestAccount(),
		MaxLogSize:     in.GetMaxLogSize(),
		DisableSpoolss: in.GetDisableSpoolss(),
		FruitAAPL:      in.GetFruitAapl(),
		WSDDEnabled:    in.GetWsddEnabled(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoCifsGlobal(*cfg), nil
}

func isCallerAuthorizedForWebdavShare(caller *domain.User, sh domain.WebdavShare) bool {
	if caller == nil {
		return false
	}
	if caller.IsAdmin {
		return true
	}
	if len(sh.AllowedUsers) == 0 && len(sh.AllowedGroups) == 0 {
		return true
	}
	for _, u := range sh.AllowedUsers {
		if u == caller.Username {
			return true
		}
	}
	for _, g := range sh.AllowedGroups {
		grp := strings.TrimPrefix(g, "@")
		if grp == caller.PrimaryGroup {
			return true
		}
		for _, sg := range caller.SupplementaryGroups {
			if grp == sg {
				return true
			}
		}
	}
	return false
}

func redactWebdavShareForNonAdmin(sh domain.WebdavShare) domain.WebdavShare {
	sh.Path = ""
	sh.AllowedUsers = nil
	sh.AllowedGroups = nil
	return sh
}

func (s *Server) ListWebdavShares(ctx context.Context, req *nasv1.ListWebdavSharesRequest) (*nasv1.ListWebdavSharesResponse, error) {
	if err := s.prereq.RequireModule("webdav"); err != nil {
		return nil, ToGRPCError(err)
	}
	items, err := s.share.ListWebdavShares(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	if caller := s.authenticateCaller(ctx); caller != nil && !caller.IsAdmin {
		filtered := make([]domain.WebdavShare, 0, len(items))
		for _, sh := range items {
			if sh.Enabled && isCallerAuthorizedForWebdavShare(caller, sh) {
				filtered = append(filtered, redactWebdavShareForNonAdmin(sh))
			}
		}
		items = filtered
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	paged, nextToken, total, err := PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.WebdavShare, 0, len(paged))
	for _, sh := range paged {
		out = append(out, toProtoWebdav(sh))
	}
	return &nasv1.ListWebdavSharesResponse{
		WebdavShares:  out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetWebdavShare(ctx context.Context, req *nasv1.GetWebdavShareRequest) (*nasv1.WebdavShare, error) {
	if err := s.prereq.RequireModule("webdav"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternWebdavShare, req.GetName())
	if err != nil {
		return nil, err
	}
	sh, err := s.share.GetWebdavShare(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	if caller := s.authenticateCaller(ctx); caller != nil && !caller.IsAdmin {
		if !sh.Enabled || !isCallerAuthorizedForWebdavShare(caller, *sh) {
			return nil, ToGRPCError(domain.ErrNotFound)
		}
		redacted := redactWebdavShareForNonAdmin(*sh)
		return toProtoWebdav(redacted), nil
	}
	return toProtoWebdav(*sh), nil
}

func (s *Server) CreateWebdavShare(ctx context.Context, req *nasv1.CreateWebdavShareRequest) (*nasv1.WebdavShare, error) {
	if err := s.prereq.RequireModule("webdav"); err != nil {
		return nil, ToGRPCError(err)
	}
	id := req.GetWebdavShareId()
	in := req.GetWebdavShare()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "webdavShares/")
	}
	created, err := s.share.CreateWebdavShare(ctx, domain.WebdavShare{
		ID:            id,
		Path:          in.GetPath(),
		Description:   in.GetDescription(),
		ReadOnly:      in.GetReadOnly(),
		AllowedUsers:  in.GetAllowedUsers(),
		AllowedGroups: in.GetAllowedGroups(),
		Enabled:       in.GetEnabled(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoWebdav(*created), nil
}

func (s *Server) UpdateWebdavShare(ctx context.Context, req *nasv1.UpdateWebdavShareRequest) (*nasv1.WebdavShare, error) {
	if err := s.prereq.RequireModule("webdav"); err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetWebdavShare()
	id, err := ParseSingleResourceID(patternWebdavShare, in.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.share.UpdateWebdavShare(ctx, domain.WebdavShare{
		ID:            id,
		Path:          in.GetPath(),
		Description:   in.GetDescription(),
		ReadOnly:      in.GetReadOnly(),
		AllowedUsers:  in.GetAllowedUsers(),
		AllowedGroups: in.GetAllowedGroups(),
		Enabled:       in.GetEnabled(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoWebdav(*updated), nil
}

func (s *Server) DeleteWebdavShare(ctx context.Context, req *nasv1.DeleteWebdavShareRequest) (*emptypb.Empty, error) {
	if err := s.prereq.RequireModule("webdav"); err != nil {
		return nil, ToGRPCError(err)
	}
	id, err := ParseSingleResourceID(patternWebdavShare, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.share.DeleteWebdavShare(ctx, id); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

// =============================================================================
// Linux Users & Groups
// =============================================================================

func (s *Server) ListUsers(ctx context.Context, req *nasv1.ListUsersRequest) (*nasv1.ListUsersResponse, error) {
	users, err := s.identity.ListUsers(ctx, req.GetIncludeSystemAccounts())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })
	paged, nextToken, total, err := PaginateSlice(users, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.User, 0, len(paged))
	for _, u := range paged {
		out = append(out, toProtoUser(u))
	}
	return &nasv1.ListUsersResponse{
		Users:         out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetUser(ctx context.Context, req *nasv1.GetUserRequest) (*nasv1.User, error) {
	id, err := ParseSingleResourceID(patternUser, req.GetName())
	if err != nil {
		return nil, err
	}
	u, err := s.identity.GetUser(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoUser(*u), nil
}

func requireAdminCaller(ctx context.Context) error {
	if caller := CallerFromContext(ctx); caller != nil && !caller.IsAdmin {
		return status.Error(codes.PermissionDenied, "administrator privileges required")
	}
	return nil
}

func (s *Server) CreateUser(ctx context.Context, req *nasv1.CreateUserRequest) (*nasv1.User, error) {
	if err := requireAdminCaller(ctx); err != nil {
		return nil, err
	}
	id := req.GetUserId()
	in := req.GetUser()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "users/")
	}
	created, err := s.identity.CreateUser(ctx, domain.User{
		ID:                  id,
		UID:                 in.GetUid(),
		PrimaryGroup:        in.GetPrimaryGroup(),
		SupplementaryGroups: in.GetSupplementaryGroups(),
		FullName:            in.GetFullName(),
		HomeDirectory:       in.GetHomeDirectory(),
		Shell:               in.GetShell(),
		SSHEnabled:          in.GetSshEnabled(),
		SSHPasswordAuth:     in.GetSshPasswordAuth(),
		SSHAuthorizedKeys:   in.GetSshAuthorizedKeys(),
		Locked:              in.GetLocked(),
		Password:            in.GetPassword(),
		IsAdmin:             in.GetIsAdmin(),
		SMBEnabled:          in.GetSmbEnabled(),
		SMBPassword:         in.GetSmbPassword(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoUser(*created), nil
}

func (s *Server) UpdateUser(ctx context.Context, req *nasv1.UpdateUserRequest) (*nasv1.User, error) {
	if err := requireAdminCaller(ctx); err != nil {
		return nil, err
	}
	in := req.GetUser()
	id, err := ParseSingleResourceID(patternUser, in.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.identity.UpdateUser(ctx, domain.User{
		ID:                  id,
		PrimaryGroup:        in.GetPrimaryGroup(),
		SupplementaryGroups: in.GetSupplementaryGroups(),
		FullName:            in.GetFullName(),
		HomeDirectory:       in.GetHomeDirectory(),
		Shell:               in.GetShell(),
		SSHEnabled:          in.GetSshEnabled(),
		SSHPasswordAuth:     in.GetSshPasswordAuth(),
		SSHAuthorizedKeys:   in.GetSshAuthorizedKeys(),
		Locked:              in.GetLocked(),
		Password:            in.GetPassword(),
		IsAdmin:             in.GetIsAdmin(),
		SMBEnabled:          in.GetSmbEnabled(),
		SMBPassword:         in.GetSmbPassword(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoUser(*updated), nil
}

func (s *Server) DeleteUser(ctx context.Context, req *nasv1.DeleteUserRequest) (*emptypb.Empty, error) {
	if err := requireAdminCaller(ctx); err != nil {
		return nil, err
	}
	id, err := ParseSingleResourceID(patternUser, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.identity.DeleteUser(ctx, id, req.GetRemoveHome()); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) ListGroups(ctx context.Context, req *nasv1.ListGroupsRequest) (*nasv1.ListGroupsResponse, error) {
	groups, err := s.identity.ListGroups(ctx, req.GetIncludeSystemGroups())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].GroupName < groups[j].GroupName })
	paged, nextToken, total, err := PaginateSlice(groups, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.Group, 0, len(paged))
	for _, g := range paged {
		out = append(out, toProtoGroup(g))
	}
	return &nasv1.ListGroupsResponse{
		Groups:        out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetGroup(ctx context.Context, req *nasv1.GetGroupRequest) (*nasv1.Group, error) {
	id, err := ParseSingleResourceID(patternGroup, req.GetName())
	if err != nil {
		return nil, err
	}
	g, err := s.identity.GetGroup(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoGroup(*g), nil
}

func (s *Server) CreateGroup(ctx context.Context, req *nasv1.CreateGroupRequest) (*nasv1.Group, error) {
	if err := requireAdminCaller(ctx); err != nil {
		return nil, err
	}
	id := req.GetGroupId()
	in := req.GetGroup()
	if id == "" && in != nil {
		id = strings.TrimPrefix(in.GetName(), "groups/")
	}
	created, err := s.identity.CreateGroup(ctx, domain.Group{
		ID:      id,
		GID:     in.GetGid(),
		Members: in.GetMembers(),
	})
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoGroup(*created), nil
}

func (s *Server) UpdateGroup(ctx context.Context, req *nasv1.UpdateGroupRequest) (*nasv1.Group, error) {
	if err := requireAdminCaller(ctx); err != nil {
		return nil, err
	}
	in := req.GetGroup()
	id, err := ParseSingleResourceID(patternGroup, in.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.identity.UpdateGroup(ctx, domain.Group{
		ID:      id,
		GID:     in.GetGid(),
		Members: in.GetMembers(),
	}, req.GetUpdateMask().GetPaths())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoGroup(*updated), nil
}

func (s *Server) DeleteGroup(ctx context.Context, req *nasv1.DeleteGroupRequest) (*emptypb.Empty, error) {
	id, err := ParseSingleResourceID(patternGroup, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.identity.DeleteGroup(ctx, id); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

// =============================================================================
// Domain -> Protobuf Mappers (using go.einride.tech/aip/resourcename.Sprint)
// =============================================================================

func toProtoSystemConfig(c *domain.SystemConfig) *nasv1.SystemConfig {
	if c == nil {
		return &nasv1.SystemConfig{}
	}
	var pools []*nasv1.DiscoveredPool
	for _, p := range c.DiscoveredPools {
		pools = append(pools, toProtoDiscoveredPool(p))
	}
	return &nasv1.SystemConfig{
		MainPool:         strings.TrimPrefix(strings.TrimSpace(c.MainPool), "zfsPools/"),
		SystemDataset:    c.SystemDataset,
		SystemMountpoint: c.SystemMountpoint,
		IsInitialized:    c.IsInitialized,
		EnabledModules:   c.EnabledModules,
		ConfigFilePath:   c.ConfigFilePath,
		AutoDiscover:     c.AutoDiscover,
		DiscoveredPools:  pools,
		WebdavPort:       c.WebdavPort,
		HttpsPort:        c.HttpsPort,
	}
}

func toProtoDiscoveredPool(p domain.DiscoveredPool) *nasv1.DiscoveredPool {
	mp := p.Mountpoint
	if strings.Contains(mp, "zfsPools") {
		mp = strings.ReplaceAll(mp, "zfsPools/", "")
		mp = strings.ReplaceAll(mp, "/zfsPools", "")
	}
	return &nasv1.DiscoveredPool{
		PoolName:      strings.TrimPrefix(strings.TrimSpace(p.PoolName), "zfsPools/"),
		HasNasSystem:  p.HasNasSystem,
		ConfigVersion: p.ConfigVersion,
		LastModified:  p.LastModified,
		IsImported:    p.IsImported,
		DatasetPath:   strings.TrimPrefix(strings.TrimSpace(p.DatasetPath), "zfsPools/"),
		Mountpoint:    mp,
	}
}

func toProtoSystemTelemetry(t *domain.SystemTelemetry) *nasv1.SystemTelemetry {
	if t == nil {
		return &nasv1.SystemTelemetry{}
	}
	var netIfaces []*nasv1.NetworkInterfaceTelemetry
	for _, n := range t.Network {
		netIfaces = append(netIfaces, &nasv1.NetworkInterfaceTelemetry{
			Name:              n.Name,
			IpAddresses:       n.IpAddresses,
			MacAddress:        n.MacAddress,
			IsUp:              n.IsUp,
			SpeedMbps:         n.SpeedMbps,
			RxBytes:           n.RxBytes,
			TxBytes:           n.TxBytes,
			RxRateBytesPerSec: n.RxRateBytesPerSec,
			TxRateBytesPerSec: n.TxRateBytesPerSec,
			IsDefault:         n.IsDefault,
			IsBridge:          n.IsBridge,
		})
	}

	var diskIo []*nasv1.DiskIoTelemetry
	for _, d := range t.DiskIo {
		diskIo = append(diskIo, &nasv1.DiskIoTelemetry{
			Name:                 d.Name,
			ReadBytes:            d.ReadBytes,
			WriteBytes:           d.WriteBytes,
			ReadRateBytesPerSec:  d.ReadRateBytesPerSec,
			WriteRateBytesPerSec: d.WriteRateBytesPerSec,
			ReadIops:             d.ReadIops,
			WriteIops:            d.WriteIops,
			IoInProgress:         d.IoInProgress,
			UtilizationPercent:   d.UtilizationPercent,
		})
	}

	var zpoolIo []*nasv1.ZpoolIoTelemetry
	for _, z := range t.ZpoolIo {
		zpoolIo = append(zpoolIo, &nasv1.ZpoolIoTelemetry{
			PoolName:             z.PoolName,
			ReadBytes:            z.ReadBytes,
			WriteBytes:           z.WriteBytes,
			ReadRateBytesPerSec:  z.ReadRateBytesPerSec,
			WriteRateBytesPerSec: z.WriteRateBytesPerSec,
			ReadIops:             z.ReadIops,
			WriteIops:            z.WriteIops,
			WaitQueue:            z.WaitQueue,
			ActiveQueue:          z.ActiveQueue,
		})
	}

	return &nasv1.SystemTelemetry{
		Cpu: &nasv1.CpuTelemetry{
			Model:              t.Cpu.Model,
			PhysicalCores:      t.Cpu.PhysicalCores,
			LogicalCores:       t.Cpu.LogicalCores,
			UsagePercent:       t.Cpu.UsagePercent,
			Load1:              t.Cpu.Load1,
			Load5:              t.Cpu.Load5,
			Load15:             t.Cpu.Load15,
			TemperatureCelsius:  t.Cpu.TemperatureCelsius,
			CoreTemperatures:    t.Cpu.CoreTemperatures,
			PackageTemperatures: t.Cpu.PackageTemperatures,
		},
		Memory: &nasv1.MemoryTelemetry{
			TotalBytes:     t.Memory.TotalBytes,
			FreeBytes:      t.Memory.FreeBytes,
			AvailableBytes: t.Memory.AvailableBytes,
			UsedBytes:      t.Memory.UsedBytes,
			ZfsArcBytes:    t.Memory.ZfsArcBytes,
			ZfsArcMaxBytes: t.Memory.ZfsArcMaxBytes,
			BuffersBytes:   t.Memory.BuffersBytes,
			CachedBytes:    t.Memory.CachedBytes,
			ServicesBytes:  t.Memory.ServicesBytes,
		},
		Host: &nasv1.HostHardwareInfo{
			Hostname:           t.Host.Hostname,
			OsName:             t.Host.OsName,
			OsVersion:          t.Host.OsVersion,
			KernelVersion:      t.Host.KernelVersion,
			Architecture:       t.Host.Architecture,
			UptimeSeconds:      t.Host.UptimeSeconds,
			MotherboardVendor:  t.Host.MotherboardVendor,
			MotherboardName:    t.Host.MotherboardName,
			MotherboardVersion: t.Host.MotherboardVersion,
			BiosVendor:         t.Host.BiosVendor,
			BiosVersion:        t.Host.BiosVersion,
			BiosDate:           t.Host.BiosDate,
			Gpus:               t.Host.Gpus,
		},
		Network: netIfaces,
		Sensors: toProtoSensorsTelemetry(t.Sensors),
		DiskIo:  diskIo,
		ZpoolIo: zpoolIo,
	}
}

func toProtoSensorsTelemetry(s domain.HardwareSensorsTelemetry) *nasv1.HardwareSensorsTelemetry {
	res := &nasv1.HardwareSensorsTelemetry{
		LmSensorsInstalled: s.LmSensorsInstalled,
	}
	if s.PowerMeter != nil {
		res.PowerMeter = &nasv1.PowerMeterTelemetry{
			DeviceName:      s.PowerMeter.DeviceName,
			Adapter:         s.PowerMeter.Adapter,
			PowerWatts:      s.PowerMeter.PowerWatts,
			IntervalSeconds: s.PowerMeter.IntervalSeconds,
		}
	}
	for _, g := range s.Gpus {
		pg := &nasv1.GpuTelemetry{
			Index:                     g.Index,
			Name:                      g.Name,
			DriverVersion:             g.DriverVersion,
			TemperatureCelsius:        g.TemperatureCelsius,
			UtilizationPercent:        g.UtilizationPercent,
			MemoryUsedBytes:           g.MemoryUsedBytes,
			MemoryTotalBytes:          g.MemoryTotalBytes,
			PowerWatts:                g.PowerWatts,
			PowerCapWatts:             g.PowerCapWatts,
			FanSpeedPercent:           g.FanSpeedPercent,
			Vendor:                    g.Vendor,
			MemoryUtilizationPercent:  g.MemoryUtilizationPercent,
			EncoderUtilizationPercent: g.EncoderUtilizationPercent,
			DecoderUtilizationPercent: g.DecoderUtilizationPercent,
			ClockGraphicsMhz:          g.ClockGraphicsMhz,
			ClockMemoryMhz:            g.ClockMemoryMhz,
			PciBusId:                  g.PciBusId,
		}
		for _, proc := range g.Processes {
			pg.Processes = append(pg.Processes, &nasv1.GpuProcessTelemetry{
				Pid:             proc.Pid,
				Name:            proc.Name,
				ProcessType:     proc.ProcessType,
				MemoryUsedBytes: proc.MemoryUsedBytes,
			})
		}
		res.Gpus = append(res.Gpus, pg)
	}
	for _, item := range s.Temperatures {
		res.Temperatures = append(res.Temperatures, &nasv1.HardwareSensorItem{
			Chip:          item.Chip,
			Adapter:       item.Adapter,
			Label:         item.Label,
			Category:      item.Category,
			CurrentValue:  item.CurrentValue,
			Unit:          item.Unit,
			HighThreshold: item.HighThreshold,
			CritThreshold: item.CritThreshold,
			Alarm:         item.Alarm,
		})
	}
	for _, item := range s.Fans {
		res.Fans = append(res.Fans, &nasv1.HardwareSensorItem{
			Chip:          item.Chip,
			Adapter:       item.Adapter,
			Label:         item.Label,
			Category:      item.Category,
			CurrentValue:  item.CurrentValue,
			Unit:          item.Unit,
			HighThreshold: item.HighThreshold,
			CritThreshold: item.CritThreshold,
			Alarm:         item.Alarm,
		})
	}
	return res
}

func toProtoLinuxFlavor(f domain.LinuxFlavor) *nasv1.LinuxFlavor {
	return &nasv1.LinuxFlavor{
		Id:                     f.ID,
		Name:                   f.Name,
		PrettyName:             f.PrettyName,
		VersionId:              f.VersionID,
		PackageManager:         f.PackageManager,
		InstallCommandTemplate: f.InstallCommandTemplate,
	}
}

func toProtoPrerequisite(p domain.Prerequisite) *nasv1.Prerequisite {
	return &nasv1.Prerequisite{
		Name:         resourcename.Sprint(patternPrerequisite, p.ID),
		DisplayName:  p.DisplayName,
		Category:     p.Category,
		Kind:         p.Kind,
		BinaryOrPath: p.BinaryOrPath,
		Status:       string(p.Status),
		Version:      p.Version,
		Details:      p.Details,
		InstallHint:  p.InstallHint,
		RequiredBy:   p.RequiredBy,
		FallbackMode: p.FallbackMode,
		CheckedTime:  timestamppb.New(p.CheckedTime),
	}
}

func fromProtoZfsVdev(v *nasv1.ZfsVdev) domain.ZfsVdev {
	if v == nil {
		return domain.ZfsVdev{}
	}
	var children []domain.ZfsVdev
	for _, c := range v.GetChildren() {
		children = append(children, fromProtoZfsVdev(c))
	}
	return domain.ZfsVdev{
		Name:           v.GetName(),
		Type:           v.GetType(),
		Layout:         v.GetLayout(),
		State:          v.GetState(),
		Path:           v.GetPath(),
		ReadErrors:     v.GetReadErrors(),
		WriteErrors:    v.GetWriteErrors(),
		ChecksumErrors: v.GetChecksumErrors(),
		Children:       children,
	}
}

func toProtoZfsVdev(v domain.ZfsVdev) *nasv1.ZfsVdev {
	var children []*nasv1.ZfsVdev
	for _, c := range v.Children {
		children = append(children, toProtoZfsVdev(c))
	}
	return &nasv1.ZfsVdev{
		Name:           v.Name,
		Type:           v.Type,
		Layout:         v.Layout,
		State:          v.State,
		Path:           v.Path,
		ReadErrors:     v.ReadErrors,
		WriteErrors:    v.WriteErrors,
		ChecksumErrors: v.ChecksumErrors,
		Children:       children,
	}
}

func toProtoZfsPool(p domain.ZfsPool) *nasv1.ZfsPool {
	var protoVdevs []*nasv1.ZfsVdev
	for _, v := range p.Vdevs {
		protoVdevs = append(protoVdevs, toProtoZfsVdev(v))
	}
	cleanID := strings.TrimPrefix(strings.TrimSpace(p.ID), "zfsPools/")
	poolName := p.PoolName
	if poolName == "" || strings.HasPrefix(poolName, "zfsPools/") {
		poolName = cleanID
	}
	mountpoint := p.Mountpoint
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" {
		mountpoint = "/mnt/" + cleanID
	} else if strings.Contains(mountpoint, "zfsPools") {
		mountpoint = strings.ReplaceAll(mountpoint, "zfsPools/", "")
		mountpoint = strings.ReplaceAll(mountpoint, "/zfsPools", "")
	}
	return &nasv1.ZfsPool{
		Name:                 resourcename.Sprint(patternZfsPool, cleanID),
		PoolName:             poolName,
		State:                p.State,
		SizeBytes:            p.SizeBytes,
		AllocatedBytes:       p.AllocatedBytes,
		FreeBytes:            p.FreeBytes,
		FragmentationPercent: p.FragmentationPercent,
		CapacityPercent:      p.CapacityPercent,
		DedupRatio:           p.DedupRatio,
		VdevLayout:           p.VdevLayout,
		Devices:              p.Devices,
		Mountpoint:           mountpoint,
		Compression:          p.Compression,
		LastScrubStatus:      p.LastScrubStatus,
		HealthDetails:        p.HealthDetails,
		Sync:                 p.Sync,
		Autotrim:             p.Autotrim,
		Vdevs:                protoVdevs,
	}
}

func toProtoZfsDataset(d domain.ZfsDataset) *nasv1.ZfsDataset {
	cleanPoolID := strings.TrimPrefix(strings.TrimSpace(d.PoolID), "zfsPools/")
	cleanID := strings.TrimPrefix(strings.TrimSpace(d.ID), "zfsPools/")
	datasetPath := strings.TrimPrefix(strings.TrimSpace(d.DatasetPath), "zfsPools/")
	mountpoint := d.Mountpoint
	if strings.Contains(mountpoint, "zfsPools") {
		mountpoint = strings.ReplaceAll(mountpoint, "zfsPools/", "")
		mountpoint = strings.ReplaceAll(mountpoint, "/zfsPools", "")
	}
	return &nasv1.ZfsDataset{
		Name:             resourcename.Sprint(patternZfsDataset, cleanPoolID, cleanID),
		DatasetPath:      datasetPath,
		Mountpoint:       mountpoint,
		UsedBytes:        d.UsedBytes,
		AvailableBytes:   d.AvailableBytes,
		ReferencedBytes:  d.ReferencedBytes,
		QuotaBytes:       d.QuotaBytes,
		Compression:      d.Compression,
		Readonly:         d.Readonly,
		Atime:            d.Atime,
		Recordsize:       d.Recordsize,
		SnapshotsCount:   d.SnapshotsCount,
		LastSnapshot:     d.LastSnapshot,
		Sync:             d.Sync,
		ReservationBytes: d.ReservationBytes,
		Dedup:            d.Dedup,
	}
}

func toProtoZfsVolume(v domain.ZfsVolume) *nasv1.ZfsVolume {
	cleanPoolID := strings.TrimPrefix(strings.TrimSpace(v.PoolID), "zfsPools/")
	cleanID := strings.TrimPrefix(strings.TrimSpace(v.ID), "zfsPools/")
	volumePath := strings.TrimPrefix(strings.TrimSpace(v.VolumePath), "zfsPools/")
	return &nasv1.ZfsVolume{
		Name:            resourcename.Sprint(patternZfsVolume, cleanPoolID, cleanID),
		VolumePath:      volumePath,
		DevicePath:      v.DevicePath,
		SizeBytes:       v.SizeBytes,
		UsedBytes:       v.UsedBytes,
		Volblocksize:    v.Volblocksize,
		Compression:     v.Compression,
		ThinProvisioned: v.ThinProvisioned,
		Sync:            v.Sync,
		Readonly:        v.Readonly,
		Dedup:           v.Dedup,
	}
}

func toProtoVM(vm domain.VirtualMachine) *nasv1.VirtualMachine {
	var protoDisks []*nasv1.VirtualMachineDisk
	for _, d := range vm.Disks {
		protoDisks = append(protoDisks, toProtoVMDisk(d))
	}
	var protoIfaces []*nasv1.VirtualMachineNetworkInterface
	for _, iface := range vm.NetworkIfaces {
		protoIfaces = append(protoIfaces, toProtoVMNetworkInterface(iface))
	}
	var protoPcis []*nasv1.VirtualMachinePciDevice
	for _, p := range vm.PciDevices {
		protoPcis = append(protoPcis, &nasv1.VirtualMachinePciDevice{
			HostAddress: p.HostAddress,
			Pcie:        p.PCIE,
			PrimaryGpu:  p.PrimaryGPU,
		})
	}
	var protoUsbs []*nasv1.VirtualMachineUsbDevice
	for _, u := range vm.UsbDevices {
		protoUsbs = append(protoUsbs, &nasv1.VirtualMachineUsbDevice{
			HostBusPort:     u.HostBusPort,
			VendorProductId: u.VendorProductID,
		})
	}
	var protoCdroms []*nasv1.VirtualMachineCdrom
	for _, c := range vm.Cdroms {
		protoCdroms = append(protoCdroms, toProtoVMCdrom(c))
	}

	return &nasv1.VirtualMachine{
		Name:                resourcename.Sprint(patternVirtualMachine, vm.ID),
		VmName:              vm.VMName,
		Uuid:                vm.UUID,
		State:               vm.State,
		Vcpus:               vm.VCPUs,
		MemoryMib:           vm.MemoryMiB,
		DiskPath:            vm.DiskPath,
		DiskSizeGib:         vm.DiskSizeGiB,
		IsoImage:            vm.ISOImage,
		CdromIsoImage:       vm.CdromIsoImage,
		NetworkBridge:       vm.NetworkBridge,
		VncPort:             vm.VNCPort,
		VncDisplay:          vm.VNCDisplay,
		Autostart:           vm.Autostart,
		OsVariant:           vm.OSVariant,
		Description:         vm.Description,
		Sockets:             vm.Sockets,
		Cores:               vm.Cores,
		CpuType:             vm.CPUType,
		CpuUnits:            vm.CPUUnits,
		CpuLimit:            vm.CPULimit,
		Numa:                vm.NUMA,
		BalloonMinMib:       vm.BalloonMinMiB,
		Hugepages:           vm.Hugepages,
		MachineType:         vm.MachineType,
		BiosType:            vm.BiosType,
		TpmVersion:          vm.TPMVersion,
		SecureBoot:          vm.SecureBoot,
		Disks:               protoDisks,
		Cdroms:              protoCdroms,
		NetworkInterfaces:   protoIfaces,
		CloudInit:           toProtoVMCloudInit(vm.CloudInit),
		PciDevices:          protoPcis,
		UsbDevices:          protoUsbs,
		AgentEnabled:        vm.AgentEnabled,
		AgentRunning:        vm.AgentRunning,
		GuestIpAddresses:    vm.GuestIPAddresses,
		GuestOsName:         vm.GuestOSName,
		GuestCpuPercent:     vm.GuestCPUPercent,
		GuestMemoryUsedMib:  vm.GuestMemoryUsedMiB,
		NetRxRate:           vm.NetRxRate,
		NetTxRate:           vm.NetTxRate,
		NetRxBytes:          vm.NetRxBytes,
		NetTxBytes:          vm.NetTxBytes,
		StartupDelaySeconds: vm.StartupDelaySeconds,
		BootOrder:           vm.BootOrder,
		WatchdogModel:       vm.WatchdogModel,
		WatchdogAction:      vm.WatchdogAction,
		DisplayType:         vm.DisplayType,
		IsTemplate:          vm.IsTemplate,
		QemuCommandlineArgs: vm.QemuCommandlineArgs,
		SerialConsoleUrl:    vm.SerialConsoleURL,
	}
}

func toProtoVMDisk(d domain.VirtualMachineDisk) *nasv1.VirtualMachineDisk {
	return &nasv1.VirtualMachineDisk{
		Id:             d.ID,
		Bus:            d.Bus,
		DiskPath:       d.DiskPath,
		SizeBytes:      d.SizeBytes,
		CacheMode:      d.CacheMode,
		Discard:        d.Discard,
		Iothread:       d.IOThread,
		ReadOnly:       d.ReadOnly,
		SsdEmulation:   d.SSDEmulation,
		Backup:         d.Backup,
		IopsLimitRead:  d.IOPSLimitRead,
		IopsLimitWrite: d.IOPSLimitWrite,
		MbpsLimitRead:  d.MbpsLimitRead,
		MbpsLimitWrite: d.MbpsLimitWrite,
	}
}

func toProtoVMCdrom(c domain.VirtualMachineCdrom) *nasv1.VirtualMachineCdrom {
	return &nasv1.VirtualMachineCdrom{
		Id:       c.ID,
		Bus:      c.Bus,
		IsoPath:  c.IsoPath,
		Bootable: c.Bootable,
	}
}

func fromProtoVMCdrom(c *nasv1.VirtualMachineCdrom) domain.VirtualMachineCdrom {
	if c == nil {
		return domain.VirtualMachineCdrom{}
	}
	return domain.VirtualMachineCdrom{
		ID:       c.GetId(),
		Bus:      c.GetBus(),
		IsoPath:  c.GetIsoPath(),
		Bootable: c.GetBootable(),
	}
}

func fromProtoVMDisk(d *nasv1.VirtualMachineDisk) domain.VirtualMachineDisk {
	if d == nil {
		return domain.VirtualMachineDisk{}
	}
	return domain.VirtualMachineDisk{
		ID:             d.GetId(),
		Bus:            d.GetBus(),
		DiskPath:       d.GetDiskPath(),
		SizeBytes:      d.GetSizeBytes(),
		CacheMode:      d.GetCacheMode(),
		Discard:        d.GetDiscard(),
		IOThread:       d.GetIothread(),
		ReadOnly:       d.GetReadOnly(),
		SSDEmulation:   d.GetSsdEmulation(),
		Backup:         d.GetBackup(),
		IOPSLimitRead:  d.GetIopsLimitRead(),
		IOPSLimitWrite: d.GetIopsLimitWrite(),
		MbpsLimitRead:  d.GetMbpsLimitRead(),
		MbpsLimitWrite: d.GetMbpsLimitWrite(),
	}
}

func toProtoVMNetworkInterface(iface domain.VirtualMachineNetworkInterface) *nasv1.VirtualMachineNetworkInterface {
	return &nasv1.VirtualMachineNetworkInterface{
		Id:            iface.ID,
		Model:         iface.Model,
		Bridge:        iface.Bridge,
		VlanTag:       iface.VlanTag,
		MacAddress:    iface.MacAddress,
		RateLimitMbps: iface.RateLimitMbps,
		Disconnected:  iface.Disconnected,
		Firewall:      iface.Firewall,
	}
}

func fromProtoVMNetworkInterface(iface *nasv1.VirtualMachineNetworkInterface) domain.VirtualMachineNetworkInterface {
	if iface == nil {
		return domain.VirtualMachineNetworkInterface{}
	}
	return domain.VirtualMachineNetworkInterface{
		ID:            iface.GetId(),
		Model:         iface.GetModel(),
		Bridge:        iface.GetBridge(),
		VlanTag:       iface.GetVlanTag(),
		MacAddress:    iface.GetMacAddress(),
		RateLimitMbps: iface.GetRateLimitMbps(),
		Disconnected:  iface.GetDisconnected(),
		Firewall:      iface.GetFirewall(),
	}
}

func toProtoVMCloudInit(c domain.VirtualMachineCloudInit) *nasv1.VirtualMachineCloudInit {
	return &nasv1.VirtualMachineCloudInit{
		User:           c.User,
		Password:       c.Password,
		SshPublicKeys:  c.SSHPublicKeys,
		IpConfig:       c.IPConfig,
		DnsNameservers: c.DNSNameservers,
		DnsSearch:      c.DNSSearch,
		CustomUserData: c.CustomUserData,
	}
}

func fromProtoVMCloudInit(c *nasv1.VirtualMachineCloudInit) domain.VirtualMachineCloudInit {
	if c == nil {
		return domain.VirtualMachineCloudInit{}
	}
	return domain.VirtualMachineCloudInit{
		User:           c.GetUser(),
		Password:       c.GetPassword(),
		SSHPublicKeys:  c.GetSshPublicKeys(),
		IPConfig:       c.GetIpConfig(),
		DNSNameservers: c.GetDnsNameservers(),
		DNSSearch:      c.GetDnsSearch(),
		CustomUserData: c.GetCustomUserData(),
	}
}

func toProtoVMSnapshot(vmID string, s domain.VirtualMachineSnapshot) *nasv1.VirtualMachineSnapshot {
	return &nasv1.VirtualMachineSnapshot{
		Name:           resourcename.Sprint(patternVirtualMachineSnapshot, vmID, s.SnapshotID),
		SnapshotId:     s.SnapshotID,
		Description:    s.Description,
		CreateTime:     timestamppb.New(s.CreateTime),
		IncludeRam:     s.IncludeRAM,
		ParentSnapshot: s.ParentSnapshot,
		VmState:        s.VMState,
	}
}

func toProtoDocker(c domain.DockerContainer) *nasv1.DockerContainer {
	return &nasv1.DockerContainer{
		Name:           resourcename.Sprint(patternDockerContainer, c.ID),
		ContainerId:    c.ContainerID,
		ContainerName:  c.ContainerName,
		Image:          c.Image,
		State:          c.State,
		StatusText:     c.StatusText,
		Ports:          c.Ports,
		Volumes:        c.Volumes,
		Environment:    c.Environment,
		RestartPolicy:  c.RestartPolicy,
		NetworkMode:    c.NetworkMode,
		CpuPercent:     c.CPUPercent,
		MemoryUsageMib: c.MemoryUsageMiB,
		CreatedAt:      c.CreatedAt,
		MemoryLimitMib: c.MemoryLimitMiB,
		Command:        c.Command,
		Privileged:     c.Privileged,
		ComposeYaml:    c.ComposeYAML,
	}
}

func toProtoLxc(c domain.LxcContainer) *nasv1.LxcContainer {
	var mps []*nasv1.LxcMountPoint
	for _, mp := range c.MountPoints {
		mps = append(mps, &nasv1.LxcMountPoint{
			HostPath:      mp.HostPath,
			ContainerPath: mp.ContainerPath,
			ReadOnly:      mp.ReadOnly,
		})
	}
	return &nasv1.LxcContainer{
		Name:            resourcename.Sprint(patternLxcContainer, c.ID),
		ContainerName:   c.ContainerName,
		State:           c.State,
		Distribution:    c.Distribution,
		Release:         c.Release,
		Architecture:    c.Architecture,
		Ipv4Address:     c.IPv4Address,
		Autostart:       c.Autostart,
		Unprivileged:    c.Unprivileged,
		RootfsPath:      c.RootfsPath,
		MemoryLimitMib:  c.MemoryLimitMiB,
		CpuCores:        c.CPUCores,
		TemplateArchive: c.TemplateArchive,
		MountPoints:     mps,
		GpuEnabled:      c.GpuEnabled,
		Description:     c.Description,
		NetworkBridge:   c.NetworkBridge,
		CpuPercent:      c.CPUPercent,
		MemoryUsedMib:   c.MemoryUsedMiB,
		NetRxRate:       c.NetRxRate,
		NetTxRate:       c.NetTxRate,
		NetRxBytes:      c.NetRxBytes,
		NetTxBytes:      c.NetTxBytes,
		InstallRecipe:       c.InstallRecipe,
		InstallScriptUrl:    c.InstallScriptURL,
		TemplateDownloadUrl: c.TemplateDownloadURL,
		IconUrl:             c.IconURL,
	}
}

func toProtoCifs(s domain.CifsShare) *nasv1.CifsShare {
	return &nasv1.CifsShare{
		Name:               resourcename.Sprint(patternCifsShare, s.ID),
		ShareName:          s.ShareName,
		Path:               s.Path,
		Comment:            s.Comment,
		ReadOnly:           s.ReadOnly,
		GuestOk:            s.GuestOk,
		Browseable:         s.Browseable,
		ValidUsers:         s.ValidUsers,
		ValidGroups:        s.ValidGroups,
		CreateMask:         s.CreateMask,
		DirectoryMask:      s.DirectoryMask,
		Enabled:            s.Enabled,
		ReadList:           s.ReadList,
		WriteList:          s.WriteList,
		ForceUser:          s.ForceUser,
		ForceGroup:         s.ForceGroup,
		GuestAccount:       s.GuestAccount,
		GuestOnly:          s.GuestOnly,
		ForceCreateMode:    s.ForceCreateMode,
		ForceDirectoryMode: s.ForceDirectoryMode,
		ShadowCopy:         s.ShadowCopy,
		RecycleBin:         s.RecycleBin,
	}
}

func toProtoCifsGlobal(c domain.CifsGlobalConfig) *nasv1.CifsGlobalConfig {
	return &nasv1.CifsGlobalConfig{
		Name:           "cifsGlobalConfig",
		Workgroup:      c.Workgroup,
		ServerString:   c.ServerString,
		Security:       c.Security,
		MapToGuest:     c.MapToGuest,
		GuestAccount:   c.GuestAccount,
		MaxLogSize:     c.MaxLogSize,
		DisableSpoolss: c.DisableSpoolss,
		FruitAapl:      c.FruitAAPL,
		WsddEnabled:    c.WSDDEnabled,
	}
}

func toProtoWebdav(s domain.WebdavShare) *nasv1.WebdavShare {
	return &nasv1.WebdavShare{
		Name:          resourcename.Sprint(patternWebdavShare, s.ID),
		ShareName:     s.ShareName,
		Path:          s.Path,
		UrlPrefix:     s.URLPrefix,
		Description:   s.Description,
		ReadOnly:      s.ReadOnly,
		AllowedUsers:  s.AllowedUsers,
		AllowedGroups: s.AllowedGroups,
		Enabled:       s.Enabled,
	}
}

func toProtoUser(u domain.User) *nasv1.User {
	return &nasv1.User{
		Name:                resourcename.Sprint(patternUser, u.ID),
		Username:            u.Username,
		Uid:                 u.UID,
		PrimaryGid:          u.PrimaryGID,
		PrimaryGroup:        u.PrimaryGroup,
		SupplementaryGroups: u.SupplementaryGroups,
		FullName:            u.FullName,
		HomeDirectory:       u.HomeDirectory,
		Shell:               u.Shell,
		SshEnabled:          u.SSHEnabled,
		SshPasswordAuth:     u.SSHPasswordAuth,
		SshAuthorizedKeys:   u.SSHAuthorizedKeys,
		Locked:              u.Locked,
		SystemAccount:       u.SystemAccount,
		IsAdmin:             u.IsAdmin,
		SmbEnabled:          u.SMBEnabled,
	}
}

func toProtoGroup(g domain.Group) *nasv1.Group {
	return &nasv1.Group{
		Name:        resourcename.Sprint(patternGroup, g.ID),
		GroupName:   g.GroupName,
		Gid:         g.GID,
		Members:     g.Members,
		SystemGroup: g.SystemGroup,
	}
}

// -----------------------------------------------------------------------------
// Application Catalog RPC Handlers
// -----------------------------------------------------------------------------

func (s *Server) ListCatalogApps(ctx context.Context, req *nasv1.ListCatalogAppsRequest) (*nasv1.ListCatalogAppsResponse, error) {
	if s.catalog == nil {
		return &nasv1.ListCatalogAppsResponse{}, nil
	}
	train := ""
	category := ""
	query := ""
	if req != nil {
		train = req.GetTrain()
		category = req.GetCategory()
		query = req.GetQuery()
	}

	apps, err := s.catalog.ListApps(ctx, train, category, query)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to list catalog apps: %v", err)
	}

	pbApps := make([]*nasv1.CatalogApp, 0, len(apps))
	for _, a := range apps {
		pbApps = append(pbApps, domainCatalogAppToPB(a))
	}

	var lastSync string
	syncT := s.catalog.LastSyncTime()
	if !syncT.IsZero() {
		lastSync = syncT.Format(time.RFC3339)
	}

	return &nasv1.ListCatalogAppsResponse{
		Apps:         pbApps,
		TotalSize:    int32(len(pbApps)),
		LastSyncTime: lastSync,
	}, nil
}

func (s *Server) GetCatalogApp(ctx context.Context, req *nasv1.GetCatalogAppRequest) (*nasv1.CatalogApp, error) {
	if s.catalog == nil {
		return nil, status.Error(codes.NotFound, "catalog service unavailable")
	}
	if req == nil || req.GetAppId() == "" {
		return nil, status.Error(codes.InvalidArgument, "app_id is required")
	}

	app, err := s.catalog.GetApp(ctx, req.GetTrain(), req.GetAppId())
	if err != nil {
		return nil, status.Errorf(codes.NotFound, "catalog app not found: %v", err)
	}

	return domainCatalogAppToPB(*app), nil
}

func (s *Server) SyncCatalog(ctx context.Context, req *nasv1.SyncCatalogRequest) (*nasv1.SyncCatalogResponse, error) {
	if s.catalog == nil {
		return nil, status.Error(codes.Unavailable, "catalog service unavailable")
	}
	force := false
	if req != nil {
		force = req.GetForce()
	}

	count, syncTime, err := s.catalog.SyncCatalog(ctx, force)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "catalog sync failed: %v", err)
	}

	return &nasv1.SyncCatalogResponse{
		Success:      true,
		Message:      fmt.Sprintf("Successfully synced %d apps from TrueNAS SCALE catalog", count),
		TotalApps:    int32(count),
		LastSyncTime: syncTime.Format(time.RFC3339),
	}, nil
}

// -----------------------------------------------------------------------------
// Native Scheduled Tasks / CronJobs
// -----------------------------------------------------------------------------

func (s *Server) ListCronJobs(ctx context.Context, req *nasv1.ListCronJobsRequest) (*nasv1.ListCronJobsResponse, error) {
	if s.cron == nil {
		return &nasv1.ListCronJobsResponse{}, nil
	}
	jobs, err := s.cron.ListJobs(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	var out []*nasv1.CronJob
	for _, j := range jobs {
		out = append(out, toProtoCronJob(j))
	}
	return &nasv1.ListCronJobsResponse{
		CronJobs:  out,
		TotalSize: int32(len(out)),
	}, nil
}

func (s *Server) GetCronJob(ctx context.Context, req *nasv1.GetCronJobRequest) (*nasv1.CronJob, error) {
	if s.cron == nil {
		return nil, status.Errorf(codes.Unavailable, "cron service is not initialized")
	}
	id := domain.CleanCronJobID(req.GetName())
	job, err := s.cron.GetJob(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoCronJob(*job), nil
}

func (s *Server) CreateCronJob(ctx context.Context, req *nasv1.CreateCronJobRequest) (*nasv1.CronJob, error) {
	if s.cron == nil {
		return nil, status.Errorf(codes.Unavailable, "cron service is not initialized")
	}
	dJob := toDomainCronJob(req.GetCronJob())
	if req.GetCronJobId() != "" {
		dJob.ID = domain.CleanCronJobID(req.GetCronJobId())
	}
	if dJob.ID == "" && req.GetCronJob() != nil {
		dJob.ID = domain.CleanCronJobID(req.GetCronJob().GetId())
		if dJob.ID == "" {
			dJob.ID = domain.CleanCronJobID(req.GetCronJob().GetName())
		}
	}
	created, err := s.cron.CreateJob(ctx, dJob)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	out := toProtoCronJob(*created)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("cron", "CREATE", out.GetName(), "Cron job created"))
	}
	return out, nil
}

func (s *Server) UpdateCronJob(ctx context.Context, req *nasv1.UpdateCronJobRequest) (*nasv1.CronJob, error) {
	if s.cron == nil {
		return nil, status.Errorf(codes.Unavailable, "cron service is not initialized")
	}
	dJob := toDomainCronJob(req.GetCronJob())
	var fields []string
	if mask := req.GetUpdateMask(); mask != nil {
		fields = mask.GetPaths()
	}
	updated, err := s.cron.UpdateJob(ctx, dJob, fields)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	out := toProtoCronJob(*updated)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("cron", "UPDATE", out.GetName(), "Cron job updated"))
	}
	return out, nil
}

func (s *Server) DeleteCronJob(ctx context.Context, req *nasv1.DeleteCronJobRequest) (*emptypb.Empty, error) {
	if s.cron == nil {
		return nil, status.Errorf(codes.Unavailable, "cron service is not initialized")
	}
	id := domain.CleanCronJobID(req.GetName())
	if err := s.cron.DeleteJob(ctx, id); err != nil {
		return nil, ToGRPCError(err)
	}
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("cron", "DELETE", req.GetName(), "Cron job deleted"))
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) RunCronJob(ctx context.Context, req *nasv1.RunCronJobRequest) (*nasv1.CronJobRun, error) {
	if s.cron == nil {
		return nil, status.Errorf(codes.Unavailable, "cron service is not initialized")
	}
	id := domain.CleanCronJobID(req.GetName())
	run, err := s.cron.RunJob(ctx, id)
	if err != nil && run == nil {
		return nil, ToGRPCError(err)
	}
	out := toProtoCronJobRun(*run)
	if s.eventBus != nil {
		s.eventBus.Publish(domain.NewEvent("cron", "RUN", req.GetName(), "Cron job triggered"))
	}
	return out, nil
}

func (s *Server) GetCronJobLogs(ctx context.Context, req *nasv1.GetCronJobLogsRequest) (*nasv1.GetCronJobLogsResponse, error) {
	if s.cron == nil {
		return nil, status.Errorf(codes.Unavailable, "cron service is not initialized")
	}
	id := domain.CleanCronJobID(req.GetName())
	logs, run, err := s.cron.GetJobLogs(ctx, id, req.GetRunId(), int(req.GetLines()))
	if err != nil && run == nil {
		return nil, ToGRPCError(err)
	}
	resp := &nasv1.GetCronJobLogsResponse{
		Logs: logs,
	}
	if run != nil {
		resp.RunId = run.RunID
		resp.Status = run.Status
		resp.ExitCode = run.ExitCode
	}
	return resp, nil
}

func toProtoCronJob(j domain.CronJob) *nasv1.CronJob {
	var envs []*nasv1.EnvVar
	for _, e := range j.Env {
		envs = append(envs, &nasv1.EnvVar{
			Name:  e.Name,
			Value: e.Value,
		})
	}
	var vols []*nasv1.VolumeMount
	for _, v := range j.Volumes {
		vols = append(vols, &nasv1.VolumeMount{
			HostPath:  v.HostPath,
			MountPath: v.MountPath,
			ReadOnly:  v.ReadOnly,
		})
	}

	protoJob := &nasv1.CronJob{
		Name:              resourcename.Sprint(patternCronJob, j.ID),
		Id:                j.ID,
		Title:             j.Title,
		Description:       j.Description,
		Schedule:          j.Schedule,
		Image:             j.Image,
		Command:           j.Command,
		Args:              j.Args,
		Env:               envs,
		Volumes:           vols,
		Enabled:           j.Enabled,
		ConcurrencyPolicy: j.ConcurrencyPolicy,
		RestartPolicy:     j.RestartPolicy,
		TimeoutSeconds:    j.TimeoutSeconds,
		State:             j.State,
		LastRunDuration:   j.LastRunDuration,
		LastRunStatus:     j.LastRunStatus,
		LastRunExitCode:   j.LastRunExitCode,
		LastRunError:      j.LastRunError,
		CreateTime:        timestamppb.New(j.CreatedAt),
		UpdateTime:        timestamppb.New(j.UpdatedAt),
	}
	if j.LastScheduleTime != nil {
		protoJob.LastScheduleTime = timestamppb.New(*j.LastScheduleTime)
	}
	if j.LastSuccessfulTime != nil {
		protoJob.LastSuccessfulTime = timestamppb.New(*j.LastSuccessfulTime)
	}
	if j.NextScheduleTime != nil {
		protoJob.NextScheduleTime = timestamppb.New(*j.NextScheduleTime)
	}
	return protoJob
}

func toDomainCronJob(p *nasv1.CronJob) domain.CronJob {
	if p == nil {
		return domain.CronJob{}
	}
	var envs []domain.EnvVar
	for _, e := range p.GetEnv() {
		envs = append(envs, domain.EnvVar{
			Name:  e.GetName(),
			Value: e.GetValue(),
		})
	}
	var vols []domain.VolumeMount
	for _, v := range p.GetVolumes() {
		vols = append(vols, domain.VolumeMount{
			HostPath:  v.GetHostPath(),
			MountPath: v.GetMountPath(),
			ReadOnly:  v.GetReadOnly(),
		})
	}
	id := p.GetId()
	if id == "" {
		id = domain.CleanCronJobID(p.GetName())
	}
	return domain.CronJob{
		Name:              p.GetName(),
		ID:                id,
		Title:             p.GetTitle(),
		Description:       p.GetDescription(),
		Schedule:          p.GetSchedule(),
		Image:             p.GetImage(),
		Command:           p.GetCommand(),
		Args:              p.GetArgs(),
		Env:               envs,
		Volumes:           vols,
		Enabled:           p.GetEnabled(),
		ConcurrencyPolicy: p.GetConcurrencyPolicy(),
		RestartPolicy:     p.GetRestartPolicy(),
		TimeoutSeconds:    p.GetTimeoutSeconds(),
	}
}

func toProtoCronJobRun(r domain.CronJobRun) *nasv1.CronJobRun {
	protoRun := &nasv1.CronJobRun{
		RunId:      r.RunID,
		JobName:    r.JobName,
		StartTime:  timestamppb.New(r.StartTime),
		Duration:   r.Duration,
		Status:     r.Status,
		ExitCode:   r.ExitCode,
		Error:      r.Error,
		LogSnippet: r.LogSnippet,
	}
	if r.EndTime != nil {
		protoRun.EndTime = timestamppb.New(*r.EndTime)
	}
	return protoRun
}

func domainCatalogAppToPB(a domain.CatalogApp) *nasv1.CatalogApp {
	var qGroups []*nasv1.CatalogQuestionGroup
	for _, g := range a.QuestionGroups {
		var qs []*nasv1.CatalogQuestion
		for _, q := range g.Questions {
			qs = append(qs, &nasv1.CatalogQuestion{
				Variable:     q.Variable,
				Label:        q.Label,
				Description:  q.Description,
				Type:         q.Type,
				DefaultValue: q.DefaultValue,
				Required:     q.Required,
				Group:        q.Group,
				Options:      q.Options,
				MountPath:    q.MountPath,
			})
		}
		qGroups = append(qGroups, &nasv1.CatalogQuestionGroup{
			Name:        g.Name,
			Description: g.Description,
			Questions:   qs,
		})
	}

	var flatQs []*nasv1.CatalogQuestion
	for _, q := range a.Questions {
		flatQs = append(flatQs, &nasv1.CatalogQuestion{
			Variable:     q.Variable,
			Label:        q.Label,
			Description:  q.Description,
			Type:         q.Type,
			DefaultValue: q.DefaultValue,
			Required:     q.Required,
			Group:        q.Group,
			Options:      q.Options,
			MountPath:    q.MountPath,
		})
	}

	return &nasv1.CatalogApp{
		AppId:          a.AppID,
		Title:          a.Title,
		Description:    a.Description,
		Category:       a.Category,
		Categories:     a.Categories,
		IconUrl:        a.IconURL,
		Home:           a.Home,
		Train:          a.Train,
		Version:        a.Version,
		AppVersion:     a.AppVersion,
		Tags:           a.Tags,
		Screenshots:    a.Screenshots,
		ComposeYaml:    a.ComposeYAML,
		DefaultPort:    int32(a.DefaultPort),
		Sources:        a.Sources,
		ContainerImage: a.ContainerImage,
		QuestionGroups: qGroups,
		Questions:      flatQs,
	}
}

// =============================================================================
// LXC Application Catalog RPCs
// =============================================================================

func (s *Server) ListLxcCatalogItems(ctx context.Context, req *nasv1.ListLxcCatalogItemsRequest) (*nasv1.ListLxcCatalogItemsResponse, error) {
	if s.lxcCatalog == nil {
		return &nasv1.ListLxcCatalogItemsResponse{}, nil
	}
	items, err := s.lxcCatalog.ListItems(ctx, req.GetSource(), req.GetCategory(), req.GetQuery())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to list LXC catalog items: %v", err)
	}

	var paged []domain.LxcCatalogItem
	var total int32
	if req.GetPageSize() > 0 || req.GetPageToken() != "" {
		var err error
		paged, _, total, err = PaginateSlice(items, req.GetPageSize(), req.GetPageToken())
		if err != nil {
			return nil, err
		}
	} else {
		paged = items
		total = int32(len(items))
	}

	out := make([]*nasv1.LxcCatalogItem, 0, len(paged))
	for _, it := range paged {
		out = append(out, toProtoLxcCatalogItem(it))
	}

	syncT := s.lxcCatalog.LastSyncTime()
	syncStr := ""
	if !syncT.IsZero() {
		syncStr = syncT.UTC().Format(time.RFC3339)
	}

	return &nasv1.ListLxcCatalogItemsResponse{
		Items:        out,
		TotalSize:    total,
		LastSyncTime: syncStr,
	}, nil
}

func (s *Server) GetLxcCatalogItem(ctx context.Context, req *nasv1.GetLxcCatalogItemRequest) (*nasv1.LxcCatalogItem, error) {
	if s.lxcCatalog == nil {
		return nil, status.Error(codes.NotFound, "LXC catalog service unavailable")
	}
	item, err := s.lxcCatalog.GetItem(ctx, req.GetId())
	if err != nil {
		return nil, status.Errorf(codes.NotFound, "LXC catalog item not found: %v", err)
	}
	return toProtoLxcCatalogItem(*item), nil
}

func (s *Server) SyncLxcCatalog(ctx context.Context, req *nasv1.SyncLxcCatalogRequest) (*nasv1.SyncLxcCatalogResponse, error) {
	if s.lxcCatalog == nil {
		return nil, status.Error(codes.Unavailable, "LXC catalog service unavailable")
	}
	count, syncTime, err := s.lxcCatalog.SyncCatalog(ctx, req.GetForce())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "LXC catalog sync failed: %v", err)
	}
	return &nasv1.SyncLxcCatalogResponse{
		Success:      true,
		Message:      fmt.Sprintf("Successfully synced %d LXC applications, appliances, and templates", count),
		TotalItems:   int32(count),
		LastSyncTime: syncTime.UTC().Format(time.RFC3339),
	}, nil
}

func toProtoLxcCatalogItem(it domain.LxcCatalogItem) *nasv1.LxcCatalogItem {
	return &nasv1.LxcCatalogItem{
		Id:                    it.ID,
		Title:                 it.Title,
		Description:           it.Description,
		Source:                it.Source,
		Category:              it.Category,
		Categories:            it.Categories,
		IconUrl:               it.IconURL,
		Website:               it.Website,
		DocumentationUrl:      it.DocumentationURL,
		BaseDistribution:      it.BaseDistribution,
		BaseRelease:           it.BaseRelease,
		Architecture:          it.Architecture,
		DefaultCpuCores:       it.DefaultCPUCores,
		DefaultMemoryLimitMib: it.DefaultMemoryLimitMiB,
		DefaultPort:           int32(it.DefaultPort),
		DownloadUrl:           it.DownloadURL,
		InstallScriptUrl:      it.InstallScriptURL,
		InstallRecipe:         it.InstallRecipe,
		PrivilegedRequired:    it.PrivilegedRequired,
		RecommendedMounts:     it.RecommendedMounts,
		GpuRecommended:        it.GpuRecommended,
	}
}

// =============================================================================
// Reactive gRPC Server-Side Streaming (Initial Feed + Delta Events)
// =============================================================================

func (s *Server) WatchDockerApps(req *nasv1.WatchDockerAppsRequest, stream nasv1.NasService_WatchDockerAppsServer) error {
	ctx := stream.Context()

	// 1. Initial snapshot feed
	listResp, err := s.ListDockerApps(ctx, &nasv1.ListDockerAppsRequest{})
	if err == nil && listResp != nil {
		if err := stream.Send(&nasv1.WatchDockerAppsResponse{
			EventType: nasv1.WatchDockerAppsResponse_SNAPSHOT,
			Snapshot:  listResp.GetDockerApps(),
		}); err != nil {
			return err
		}
	}

	if s.eventBus == nil {
		<-ctx.Done()
		return ctx.Err()
	}

	eventsCh := s.eventBus.Subscribe(ctx)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case evt, ok := <-eventsCh:
			if !ok {
				return nil
			}
			if evt.Topic != "docker" {
				continue
			}

			if strings.HasPrefix(evt.Resource, "dockerApps/") {
				action := strings.ToUpper(evt.Action)
				if action == "DELETE" || action == "DESTROY" {
					if err := stream.Send(&nasv1.WatchDockerAppsResponse{
						EventType: nasv1.WatchDockerAppsResponse_DELETED,
						DockerApp: &nasv1.DockerApp{Name: evt.Resource},
					}); err != nil {
						return err
					}
				} else {
					app, err := s.GetDockerApp(ctx, &nasv1.GetDockerAppRequest{Name: evt.Resource})
					if err == nil && app != nil {
						evtType := nasv1.WatchDockerAppsResponse_MODIFIED
						if action == "CREATE" {
							evtType = nasv1.WatchDockerAppsResponse_ADDED
						}
						if err := stream.Send(&nasv1.WatchDockerAppsResponse{
							EventType: evtType,
							DockerApp: app,
						}); err != nil {
							return err
						}
					}
				}
			} else if evt.Payload != nil {
				if appId, ok := evt.Payload["appId"].(string); ok && appId != "" {
					appName := "dockerApps/" + appId
					app, err := s.GetDockerApp(ctx, &nasv1.GetDockerAppRequest{Name: appName})
					if err == nil && app != nil {
						_ = stream.Send(&nasv1.WatchDockerAppsResponse{
							EventType: nasv1.WatchDockerAppsResponse_MODIFIED,
							DockerApp: app,
						})
					}
				}
			}
		}
	}
}

func (s *Server) WatchDockerContainers(req *nasv1.WatchDockerContainersRequest, stream nasv1.NasService_WatchDockerContainersServer) error {
	ctx := stream.Context()

	// 1. Initial snapshot feed
	listResp, err := s.ListDockerContainers(ctx, &nasv1.ListDockerContainersRequest{})
	if err == nil && listResp != nil {
		if err := stream.Send(&nasv1.WatchDockerContainersResponse{
			EventType: nasv1.WatchDockerContainersResponse_SNAPSHOT,
			Snapshot:  listResp.GetDockerContainers(),
		}); err != nil {
			return err
		}
	}

	if s.eventBus == nil {
		<-ctx.Done()
		return ctx.Err()
	}

	eventsCh := s.eventBus.Subscribe(ctx)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case evt, ok := <-eventsCh:
			if !ok {
				return nil
			}
			if evt.Topic != "docker" {
				continue
			}

			res := evt.Resource
			if !strings.HasPrefix(res, "dockerContainers/") {
				if cName, ok := evt.Payload["container"].(string); ok && cName != "" {
					res = "dockerContainers/" + cName
				} else {
					continue
				}
			}

			action := strings.ToUpper(evt.Action)
			if action == "DELETE" || action == "DESTROY" || action == "DIE" {
				_ = stream.Send(&nasv1.WatchDockerContainersResponse{
					EventType:       nasv1.WatchDockerContainersResponse_DELETED,
					DockerContainer: &nasv1.DockerContainer{Name: res},
				})
			} else {
				c, err := s.GetDockerContainer(ctx, &nasv1.GetDockerContainerRequest{Name: res})
				if err == nil && c != nil {
					evtType := nasv1.WatchDockerContainersResponse_MODIFIED
					if action == "CREATE" {
						evtType = nasv1.WatchDockerContainersResponse_ADDED
					}
					_ = stream.Send(&nasv1.WatchDockerContainersResponse{
						EventType:       evtType,
						DockerContainer: c,
					})
				}
			}
		}
	}
}

func (s *Server) WatchVirtualMachines(req *nasv1.WatchVirtualMachinesRequest, stream nasv1.NasService_WatchVirtualMachinesServer) error {
	ctx := stream.Context()

	// 1. Initial snapshot feed
	listResp, err := s.ListVirtualMachines(ctx, &nasv1.ListVirtualMachinesRequest{})
	if err == nil && listResp != nil {
		if err := stream.Send(&nasv1.WatchVirtualMachinesResponse{
			EventType: nasv1.WatchVirtualMachinesResponse_SNAPSHOT,
			Snapshot:  listResp.GetVirtualMachines(),
		}); err != nil {
			return err
		}
	}

	if s.eventBus == nil {
		<-ctx.Done()
		return ctx.Err()
	}

	eventsCh := s.eventBus.Subscribe(ctx)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case evt, ok := <-eventsCh:
			if !ok {
				return nil
			}
			if evt.Topic != "kvm" || !strings.HasPrefix(evt.Resource, "virtualMachines/") {
				continue
			}

			action := strings.ToUpper(evt.Action)
			if action == "DELETE" || action == "UNDEFINED" {
				_ = stream.Send(&nasv1.WatchVirtualMachinesResponse{
					EventType:      nasv1.WatchVirtualMachinesResponse_DELETED,
					VirtualMachine: &nasv1.VirtualMachine{Name: evt.Resource},
				})
			} else {
				vm, err := s.GetVirtualMachine(ctx, &nasv1.GetVirtualMachineRequest{Name: evt.Resource})
				if err == nil && vm != nil {
					evtType := nasv1.WatchVirtualMachinesResponse_MODIFIED
					if action == "CREATE" {
						evtType = nasv1.WatchVirtualMachinesResponse_ADDED
					}
					_ = stream.Send(&nasv1.WatchVirtualMachinesResponse{
						EventType:      evtType,
						VirtualMachine: vm,
					})
				}
			}
		}
	}
}

func (s *Server) WatchLxcContainers(req *nasv1.WatchLxcContainersRequest, stream nasv1.NasService_WatchLxcContainersServer) error {
	ctx := stream.Context()

	// 1. Initial snapshot feed
	listResp, err := s.ListLxcContainers(ctx, &nasv1.ListLxcContainersRequest{})
	if err == nil && listResp != nil {
		if err := stream.Send(&nasv1.WatchLxcContainersResponse{
			EventType: nasv1.WatchLxcContainersResponse_SNAPSHOT,
			Snapshot:  listResp.GetLxcContainers(),
		}); err != nil {
			return err
		}
	}

	if s.eventBus == nil {
		<-ctx.Done()
		return ctx.Err()
	}

	eventsCh := s.eventBus.Subscribe(ctx)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case evt, ok := <-eventsCh:
			if !ok {
				return nil
			}
			if evt.Topic != "lxc" || !strings.HasPrefix(evt.Resource, "lxcContainers/") {
				continue
			}

			action := strings.ToUpper(evt.Action)
			if action == "DELETE" {
				_ = stream.Send(&nasv1.WatchLxcContainersResponse{
					EventType:    nasv1.WatchLxcContainersResponse_DELETED,
					LxcContainer: &nasv1.LxcContainer{Name: evt.Resource},
				})
			} else {
				c, err := s.GetLxcContainer(ctx, &nasv1.GetLxcContainerRequest{Name: evt.Resource})
				if err == nil && c != nil {
					evtType := nasv1.WatchLxcContainersResponse_MODIFIED
					if action == "CREATE" {
						evtType = nasv1.WatchLxcContainersResponse_ADDED
					}
					_ = stream.Send(&nasv1.WatchLxcContainersResponse{
						EventType:    evtType,
						LxcContainer: c,
					})
				}
			}
		}
	}
}

func (s *Server) StreamSystemTelemetry(req *nasv1.StreamSystemTelemetryRequest, stream nasv1.NasService_StreamSystemTelemetryServer) error {
	ctx := stream.Context()
	interval := 2 * time.Second
	if req != nil && req.GetIntervalSeconds() > 0 {
		interval = time.Duration(req.GetIntervalSeconds()) * time.Second
	}

	// 1. Immediate initial sample
	if telem, err := s.GetSystemTelemetry(ctx, &nasv1.GetSystemTelemetryRequest{}); err == nil && telem != nil {
		if err := stream.Send(telem); err != nil {
			return err
		}
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if telem, err := s.GetSystemTelemetry(ctx, &nasv1.GetSystemTelemetryRequest{}); err == nil && telem != nil {
				if err := stream.Send(telem); err != nil {
					return err
				}
			}
		}
	}
}

func (s *Server) WatchResources(req *nasv1.WatchResourcesRequest, stream nasv1.NasService_WatchResourcesServer) error {
	ctx := stream.Context()
	filter := make(map[string]bool)
	if req != nil {
		for _, rt := range req.GetResourceTypes() {
			filter[rt] = true
		}
	}
	match := func(rt string) bool {
		return len(filter) == 0 || filter[rt]
	}

	protoMarshaler := protojson.MarshalOptions{EmitUnpopulated: true}
	sendChange := func(rt string, evtType nasv1.WatchResourceChange_EventType, name string, entity any) error {
		var payloadStr string
		if pm, ok := entity.(proto.Message); ok {
			b, err := protoMarshaler.Marshal(pm)
			if err != nil {
				return err
			}
			payloadStr = string(b)
		} else {
			switch items := entity.(type) {
			case []*nasv1.DockerApp:
				var parts []string
				for _, it := range items {
					b, err := protoMarshaler.Marshal(it)
					if err == nil {
						parts = append(parts, string(b))
					}
				}
				payloadStr = "[" + strings.Join(parts, ",") + "]"
			case []*nasv1.DockerContainer:
				var parts []string
				for _, it := range items {
					b, err := protoMarshaler.Marshal(it)
					if err == nil {
						parts = append(parts, string(b))
					}
				}
				payloadStr = "[" + strings.Join(parts, ",") + "]"
			case []*nasv1.VirtualMachine:
				var parts []string
				for _, it := range items {
					b, err := protoMarshaler.Marshal(it)
					if err == nil {
						parts = append(parts, string(b))
					}
				}
				payloadStr = "[" + strings.Join(parts, ",") + "]"
			case []*nasv1.LxcContainer:
				var parts []string
				for _, it := range items {
					b, err := protoMarshaler.Marshal(it)
					if err == nil {
						parts = append(parts, string(b))
					}
				}
				payloadStr = "[" + strings.Join(parts, ",") + "]"
			default:
				b, err := json.Marshal(entity)
				if err != nil {
					return err
				}
				payloadStr = string(b)
			}
		}
		return stream.Send(&nasv1.WatchResourceChange{
			ResourceType: rt,
			EventType:    evtType,
			ResourceName: name,
			JsonPayload:  payloadStr,
		})
	}

	// 1. Initial snapshot feed for requested resource types
	if match("dockerApps") {
		if resp, err := s.ListDockerApps(ctx, &nasv1.ListDockerAppsRequest{}); err == nil && resp != nil {
			_ = sendChange("dockerApps", nasv1.WatchResourceChange_SNAPSHOT, "dockerApps", resp.GetDockerApps())
		}
	}
	if match("dockerContainers") {
		if resp, err := s.ListDockerContainers(ctx, &nasv1.ListDockerContainersRequest{}); err == nil && resp != nil {
			_ = sendChange("dockerContainers", nasv1.WatchResourceChange_SNAPSHOT, "dockerContainers", resp.GetDockerContainers())
		}
	}
	if match("virtualMachines") {
		if resp, err := s.ListVirtualMachines(ctx, &nasv1.ListVirtualMachinesRequest{}); err == nil && resp != nil {
			_ = sendChange("virtualMachines", nasv1.WatchResourceChange_SNAPSHOT, "virtualMachines", resp.GetVirtualMachines())
		}
	}
	if match("lxcContainers") {
		if resp, err := s.ListLxcContainers(ctx, &nasv1.ListLxcContainersRequest{}); err == nil && resp != nil {
			_ = sendChange("lxcContainers", nasv1.WatchResourceChange_SNAPSHOT, "lxcContainers", resp.GetLxcContainers())
		}
	}
	if match("telemetry") {
		if telem, err := s.GetSystemTelemetry(ctx, &nasv1.GetSystemTelemetryRequest{}); err == nil && telem != nil {
			_ = sendChange("telemetry", nasv1.WatchResourceChange_SNAPSHOT, "telemetry", telem)
		}
	}
	if match("cronJobs") {
		if resp, err := s.ListCronJobs(ctx, &nasv1.ListCronJobsRequest{}); err == nil && resp != nil {
			_ = sendChange("cronJobs", nasv1.WatchResourceChange_SNAPSHOT, "cronJobs", resp.GetCronJobs())
		}
	}

	if s.eventBus == nil {
		<-ctx.Done()
		return ctx.Err()
	}

	eventsCh := s.eventBus.Subscribe(ctx)
	var telemTicker *time.Ticker
	var telemChan <-chan time.Time
	if match("telemetry") {
		telemTicker = time.NewTicker(2 * time.Second)
		defer telemTicker.Stop()
		telemChan = telemTicker.C
	}

	var workloadTicker *time.Ticker
	var workloadChan <-chan time.Time
	if match("dockerApps") || match("dockerContainers") || match("virtualMachines") || match("lxcContainers") {
		workloadTicker = time.NewTicker(3 * time.Second)
		defer workloadTicker.Stop()
		workloadChan = workloadTicker.C
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-telemChan:
			if telem, err := s.GetSystemTelemetry(ctx, &nasv1.GetSystemTelemetryRequest{}); err == nil && telem != nil {
				_ = sendChange("telemetry", nasv1.WatchResourceChange_MODIFIED, "telemetry", telem)
			}
		case <-workloadChan:
			if match("dockerApps") {
				if resp, err := s.ListDockerApps(ctx, &nasv1.ListDockerAppsRequest{}); err == nil && resp != nil {
					_ = sendChange("dockerApps", nasv1.WatchResourceChange_SNAPSHOT, "dockerApps", resp.GetDockerApps())
				}
			}
			if match("dockerContainers") {
				if resp, err := s.ListDockerContainers(ctx, &nasv1.ListDockerContainersRequest{}); err == nil && resp != nil {
					_ = sendChange("dockerContainers", nasv1.WatchResourceChange_SNAPSHOT, "dockerContainers", resp.GetDockerContainers())
				}
			}
			if match("virtualMachines") {
				if resp, err := s.ListVirtualMachines(ctx, &nasv1.ListVirtualMachinesRequest{}); err == nil && resp != nil {
					_ = sendChange("virtualMachines", nasv1.WatchResourceChange_SNAPSHOT, "virtualMachines", resp.GetVirtualMachines())
				}
			}
			if match("lxcContainers") {
				if resp, err := s.ListLxcContainers(ctx, &nasv1.ListLxcContainersRequest{}); err == nil && resp != nil {
					_ = sendChange("lxcContainers", nasv1.WatchResourceChange_SNAPSHOT, "lxcContainers", resp.GetLxcContainers())
				}
			}
		case evt, ok := <-eventsCh:
			if !ok {
				return nil
			}
			switch evt.Topic {
			case "docker":
				if match("dockerApps") && strings.HasPrefix(evt.Resource, "dockerApps/") {
					act := strings.ToUpper(evt.Action)
					if act == "DELETE" || act == "DESTROY" {
						// Only send DELETED if the compose application itself no longer exists.
						// Sub-container exit or destroy events must not delete the compose application.
						if app, err := s.GetDockerApp(ctx, &nasv1.GetDockerAppRequest{Name: evt.Resource}); err == nil && app != nil {
							_ = sendChange("dockerApps", nasv1.WatchResourceChange_MODIFIED, evt.Resource, app)
						} else {
							_ = sendChange("dockerApps", nasv1.WatchResourceChange_DELETED, evt.Resource, map[string]string{"name": evt.Resource})
						}
					} else {
						if app, err := s.GetDockerApp(ctx, &nasv1.GetDockerAppRequest{Name: evt.Resource}); err == nil && app != nil {
							evtType := nasv1.WatchResourceChange_MODIFIED
							if act == "CREATE" {
								evtType = nasv1.WatchResourceChange_ADDED
							}
							_ = sendChange("dockerApps", evtType, evt.Resource, app)
						}
					}
				} else if match("dockerApps") && evt.Payload != nil {
					if appId, ok := evt.Payload["appId"].(string); ok && appId != "" {
						appName := "dockerApps/" + appId
						if app, err := s.GetDockerApp(ctx, &nasv1.GetDockerAppRequest{Name: appName}); err == nil && app != nil {
							_ = sendChange("dockerApps", nasv1.WatchResourceChange_MODIFIED, appName, app)
						}
					}
				}
				if match("dockerContainers") {
					res := evt.Resource
					if !strings.HasPrefix(res, "dockerContainers/") && evt.Payload != nil {
						if cName, ok := evt.Payload["container"].(string); ok && cName != "" {
							res = "dockerContainers/" + cName
						}
					}
					if strings.HasPrefix(res, "dockerContainers/") {
						act := strings.ToUpper(evt.Action)
						if act == "DELETE" || act == "DESTROY" || act == "DIE" {
							_ = sendChange("dockerContainers", nasv1.WatchResourceChange_DELETED, res, map[string]string{"name": res})
						} else {
							if c, err := s.GetDockerContainer(ctx, &nasv1.GetDockerContainerRequest{Name: res}); err == nil && c != nil {
								evtType := nasv1.WatchResourceChange_MODIFIED
								if act == "CREATE" {
									evtType = nasv1.WatchResourceChange_ADDED
								}
								_ = sendChange("dockerContainers", evtType, res, c)
							}
						}
					}
				}
			case "kvm":
				if match("virtualMachines") && strings.HasPrefix(evt.Resource, "virtualMachines/") {
					act := strings.ToUpper(evt.Action)
					if act == "DELETE" || act == "UNDEFINED" {
						_ = sendChange("virtualMachines", nasv1.WatchResourceChange_DELETED, evt.Resource, map[string]string{"name": evt.Resource})
					} else {
						if vm, err := s.GetVirtualMachine(ctx, &nasv1.GetVirtualMachineRequest{Name: evt.Resource}); err == nil && vm != nil {
							evtType := nasv1.WatchResourceChange_MODIFIED
							if act == "CREATE" {
								evtType = nasv1.WatchResourceChange_ADDED
							}
							_ = sendChange("virtualMachines", evtType, evt.Resource, vm)
						}
					}
				}
			case "lxc":
				if match("lxcContainers") && strings.HasPrefix(evt.Resource, "lxcContainers/") {
					act := strings.ToUpper(evt.Action)
					if act == "DELETE" {
						_ = sendChange("lxcContainers", nasv1.WatchResourceChange_DELETED, evt.Resource, map[string]string{"name": evt.Resource})
					} else {
						if c, err := s.GetLxcContainer(ctx, &nasv1.GetLxcContainerRequest{Name: evt.Resource}); err == nil && c != nil {
							evtType := nasv1.WatchResourceChange_MODIFIED
							if act == "CREATE" {
								evtType = nasv1.WatchResourceChange_ADDED
							}
							_ = sendChange("lxcContainers", evtType, evt.Resource, c)
						}
					}
				}
			case "cron":
				if match("cronJobs") && strings.HasPrefix(evt.Resource, "cronJobs/") {
					act := strings.ToUpper(evt.Action)
					if act == "DELETE" {
						_ = sendChange("cronJobs", nasv1.WatchResourceChange_DELETED, evt.Resource, map[string]string{"name": evt.Resource})
					} else {
						if c, err := s.GetCronJob(ctx, &nasv1.GetCronJobRequest{Name: evt.Resource}); err == nil && c != nil {
							evtType := nasv1.WatchResourceChange_MODIFIED
							if act == "CREATE" {
								evtType = nasv1.WatchResourceChange_ADDED
							}
							_ = sendChange("cronJobs", evtType, evt.Resource, c)
						}
					}
				}
			}
		}
	}
}

