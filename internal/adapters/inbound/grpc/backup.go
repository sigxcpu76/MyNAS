package grpcadapter

import (
	"context"
	"strings"

	"github.com/sigxcpu/nas/internal/domain"
	nasv1 "github.com/sigxcpu/nas/internal/gen/nas/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const patternConfigBackup = "configBackups/{config_backup}"

func (s *Server) requireBackup() error {
	if s.backup == nil {
		return status.Error(codes.Unimplemented, "config backup service is not enabled")
	}
	return nil
}

func (s *Server) ListConfigBackups(ctx context.Context, req *nasv1.ListConfigBackupsRequest) (*nasv1.ListConfigBackupsResponse, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	backups, err := s.backup.ListBackups(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	page, nextToken, total, err := PaginateSlice(backups, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := make([]*nasv1.ConfigBackup, 0, len(page))
	for _, b := range page {
		out = append(out, toProtoConfigBackup(&b))
	}
	return &nasv1.ListConfigBackupsResponse{
		ConfigBackups: out,
		NextPageToken: nextToken,
		TotalSize:     total,
	}, nil
}

func (s *Server) GetConfigBackup(ctx context.Context, req *nasv1.GetConfigBackupRequest) (*nasv1.ConfigBackup, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	id, err := ParseSingleResourceID(patternConfigBackup, req.GetName())
	if err != nil {
		return nil, err
	}
	b, err := s.backup.GetBackup(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoConfigBackup(b), nil
}

func (s *Server) CreateConfigBackup(ctx context.Context, req *nasv1.CreateConfigBackupRequest) (*nasv1.ConfigBackup, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	b, err := s.backup.CreateBackup(ctx, req.GetDescription(), req.GetSections(), req.GetIncludeSecrets(), domain.BackupTriggerManual)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoConfigBackup(b), nil
}

func (s *Server) DeleteConfigBackup(ctx context.Context, req *nasv1.DeleteConfigBackupRequest) (*emptypb.Empty, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	id, err := ParseSingleResourceID(patternConfigBackup, req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.backup.DeleteBackup(ctx, id); err != nil {
		return nil, ToGRPCError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *Server) DownloadConfigBackup(ctx context.Context, req *nasv1.DownloadConfigBackupRequest) (*nasv1.DownloadConfigBackupResponse, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	id, err := ParseSingleResourceID(patternConfigBackup, req.GetName())
	if err != nil {
		return nil, err
	}
	meta, raw, err := s.backup.DownloadBackup(ctx, id)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return &nasv1.DownloadConfigBackupResponse{
		Filename:    meta.ID + ".tar.gz",
		ContentType: "application/gzip",
		Data:        raw,
	}, nil
}

func (s *Server) PlanConfigRestore(ctx context.Context, req *nasv1.PlanConfigRestoreRequest) (*nasv1.RestorePlan, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	backupID := ""
	if strings.TrimSpace(req.GetName()) != "" {
		id, err := ParseSingleResourceID(patternConfigBackup, req.GetName())
		if err != nil {
			return nil, err
		}
		backupID = id
	}
	plan, err := s.backup.PlanRestore(ctx, backupID, req.GetBundleData(), req.GetSections())
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoRestorePlan(plan), nil
}

func (s *Server) ApplyConfigRestore(ctx context.Context, req *nasv1.ApplyConfigRestoreRequest) (*nasv1.ApplyConfigRestoreResponse, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	backupID := ""
	if strings.TrimSpace(req.GetName()) != "" {
		id, err := ParseSingleResourceID(patternConfigBackup, req.GetName())
		if err != nil {
			return nil, err
		}
		backupID = id
	}
	res, err := s.backup.ApplyRestore(
		ctx,
		backupID,
		req.GetBundleData(),
		req.GetSections(),
		req.GetCreateSafetyBackup(),
		req.GetOverwriteExisting(),
	)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	safetyName := ""
	if res.SafetyBackupID != "" {
		safetyName = "configBackups/" + res.SafetyBackupID
	}
	return &nasv1.ApplyConfigRestoreResponse{
		SafetyBackupName: safetyName,
		AppliedSections:  res.AppliedSections,
		Warnings:         res.Warnings,
	}, nil
}

func (s *Server) GetBackupSchedule(ctx context.Context, _ *nasv1.GetBackupScheduleRequest) (*nasv1.BackupSchedule, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	sched, err := s.backup.GetSchedule(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoBackupSchedule(sched), nil
}

func (s *Server) UpdateBackupSchedule(ctx context.Context, req *nasv1.UpdateBackupScheduleRequest) (*nasv1.BackupSchedule, error) {
	if err := s.requireBackup(); err != nil {
		return nil, err
	}
	if req.GetSchedule() == nil {
		return nil, status.Error(codes.InvalidArgument, "schedule is required")
	}

	current, err := s.backup.GetSchedule(ctx)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	in := req.GetSchedule()
	updated := *current

	paths := req.GetUpdateMask().GetPaths()
	if len(paths) == 0 {
		updated.Enabled = in.GetEnabled()
		updated.Schedule = in.GetSchedule()
		updated.Sections = in.GetSections()
		updated.IncludeSecrets = in.GetIncludeSecrets()
		updated.KeepLast = int(in.GetKeepLast())
		if in.GetStorageDir() != "" {
			updated.StorageDir = in.GetStorageDir()
		}
	} else {
		for _, p := range paths {
			switch p {
			case "enabled":
				updated.Enabled = in.GetEnabled()
			case "schedule":
				updated.Schedule = in.GetSchedule()
			case "sections":
				updated.Sections = in.GetSections()
			case "include_secrets":
				updated.IncludeSecrets = in.GetIncludeSecrets()
			case "keep_last":
				updated.KeepLast = int(in.GetKeepLast())
			case "storage_dir":
				updated.StorageDir = in.GetStorageDir()
			}
		}
	}

	saved, err := s.backup.UpdateSchedule(ctx, updated)
	if err != nil {
		return nil, ToGRPCError(err)
	}
	return toProtoBackupSchedule(saved), nil
}

func toProtoConfigBackup(b *domain.ConfigBackup) *nasv1.ConfigBackup {
	if b == nil {
		return nil
	}
	pb := &nasv1.ConfigBackup{
		Name:            "configBackups/" + b.ID,
		Id:              b.ID,
		Description:     b.Description,
		Hostname:        b.Hostname,
		NanVersion:      b.NaNVersion,
		SchemaVersion:   int32(b.SchemaVersion),
		IncludesSecrets: b.IncludesSecrets,
		Sections:        b.Sections,
		SizeBytes:       b.SizeBytes,
		Sha256:          b.SHA256,
		Trigger:         b.Trigger,
	}
	if !b.CreateTime.IsZero() {
		pb.CreateTime = timestamppb.New(b.CreateTime)
	}
	return pb
}

func toProtoBackupSchedule(s *domain.BackupSchedule) *nasv1.BackupSchedule {
	if s == nil {
		return nil
	}
	pb := &nasv1.BackupSchedule{
		Enabled:        s.Enabled,
		Schedule:       s.Schedule,
		Sections:       s.Sections,
		IncludeSecrets: s.IncludeSecrets,
		KeepLast:       int32(s.KeepLast),
		StorageDir:     s.StorageDir,
		LastError:      s.LastError,
	}
	if !s.LastRunTime.IsZero() {
		pb.LastRunTime = timestamppb.New(s.LastRunTime)
	}
	if !s.NextRunTime.IsZero() {
		pb.NextRunTime = timestamppb.New(s.NextRunTime)
	}
	return pb
}

func toProtoRestorePlan(p *domain.RestorePlan) *nasv1.RestorePlan {
	if p == nil {
		return nil
	}
	sections := make([]*nasv1.SectionDiff, 0, len(p.Sections))
	for _, sec := range p.Sections {
		items := make([]*nasv1.RestoreItemDiff, 0, len(sec.Items))
		for _, it := range sec.Items {
			items = append(items, &nasv1.RestoreItemDiff{
				Path:   it.Path,
				Action: it.Action,
				Detail: it.Detail,
			})
		}
		sections = append(sections, &nasv1.SectionDiff{
			Section:  sec.Section,
			Items:    items,
			Warnings: sec.Warnings,
		})
	}
	return &nasv1.RestorePlan{
		BackupId:        p.BackupID,
		Hostname:        p.Hostname,
		NanVersion:      p.NaNVersion,
		SchemaVersion:   int32(p.SchemaVersion),
		IncludesSecrets: p.IncludesSecrets,
		Sections:        sections,
		Warnings:        p.Warnings,
	}
}
