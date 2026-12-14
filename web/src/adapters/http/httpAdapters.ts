/**
 * Concrete HTTP Outbound Adapters implementing all Port Interfaces
 * against the Google AIP `/v1/...` REST/JSON endpoints.
 * Handles both camelCase (`protojson` default) and snake_case field names,
 * plus `int64` string/number normalization via `normalizeInt64`.
 */

import type {
  AuthSession,
  CatalogApp,
  CatalogQuestion,
  CatalogQuestionGroup,
  CifsShare,
  CifsGlobalConfig,
  CronJob,
  CronVolumeMount,
  CronEnvVar,
  CronJobRun,
  DirectoryList,
  Disk,
  DiskPartition,
  DiscoveredPool,
  DockerApp,
  DockerAppContainer,
  DockerAppUpgradeProgress,
  DockerAppUpgradeProgressCallback,
  DockerConfig,
  DockerContainer,
  DockerNetworkInfo,
  Group,
  HostPortStatus,
  LinuxFlavor,
  LxcCatalogItem,
  LxcContainer,
  Prerequisite,
  PrerequisiteSummary,
  SmartParameter,
  StorageImage,
  SystemConfig,
  SystemTelemetry,
  SystemUpdateInfo,
  ApplyUpdateResult,
  UploadProgressCallback,
  User,
  VirtualMachine,
  VirtualMachineCloudInit,
  VirtualMachineConsoleSession,
  VirtualMachineDisk,
  VirtualMachineNetworkInterface,
  VirtualMachineSnapshot,
  WebdavShare,
  ZfsDataset,
  ZfsPool,
  ZfsVdev,
  ZfsVolume,
  DockerRegistry,
  DockerRegistryInput,
  UserPreferences,
} from '../../domain/models';
import type {
  AuthPort,
  CatalogPort,
  DiskPort,
  DockerAppPort,
  DockerPort,
  IdentityPort,
  KvmPort,
  LxcPort,
  PrerequisitePort,
  SharePort,
  SystemPort,
  ZfsPort,
} from '../../ports/outbound';
import { AipClient, normalizeInt64 } from './aipClient';

// ---------------------------------------------------------------------------
// Mappers (protojson camelCase + snake_case compatibility + int64 coercion)
// ---------------------------------------------------------------------------

export function resolveHostUrl(url: string): string {
  if (!url) return '';
  if (typeof window !== 'undefined' && window.location && window.location.hostname) {
    const host = window.location.hostname;
    return url.replace(/:\/\/(?:localhost|127\.0\.0\.1|0\.0\.0\.0)(?::|\/|$)/, (match) => {
      return match.replace(/localhost|127\.0\.0\.1|0\.0\.0\.0/, host);
    });
  }
  return url;
}

export function mapUser(raw: any): User {
  if (!raw) {
    return {
      name: '',
      username: '',
      uid: 0,
      primaryGid: 0,
      primaryGroup: '',
      supplementaryGroups: [],
      fullName: '',
      homeDirectory: '',
      shell: '/bin/bash',
      sshEnabled: false,
      sshPasswordAuth: false,
      sshAuthorizedKeys: [],
      locked: false,
      systemAccount: false,
      isAdmin: false,
    };
  }
  return {
    name: raw.name ?? '',
    username: raw.username ?? '',
    uid: Number(raw.uid ?? 0),
    primaryGid: Number(raw.primaryGid ?? raw.primary_gid ?? 0),
    primaryGroup: raw.primaryGroup ?? raw.primary_group ?? '',
    supplementaryGroups: Array.isArray(raw.supplementaryGroups ?? raw.supplementary_groups)
      ? (raw.supplementaryGroups ?? raw.supplementary_groups)
      : [],
    fullName: raw.fullName ?? raw.full_name ?? '',
    homeDirectory: raw.homeDirectory ?? raw.home_directory ?? '',
    shell: raw.shell ?? '/bin/bash',
    sshEnabled: Boolean(raw.sshEnabled ?? raw.ssh_enabled ?? false),
    sshPasswordAuth: Boolean(raw.sshPasswordAuth ?? raw.ssh_password_auth ?? false),
    sshAuthorizedKeys: Array.isArray(raw.sshAuthorizedKeys ?? raw.ssh_authorized_keys)
      ? (raw.sshAuthorizedKeys ?? raw.ssh_authorized_keys)
      : [],
    locked: Boolean(raw.locked ?? false),
    systemAccount: Boolean(raw.systemAccount ?? raw.system_account ?? false),
    isAdmin: Boolean(raw.isAdmin ?? raw.is_admin ?? false),
    smbEnabled: Boolean(raw.smbEnabled ?? raw.smb_enabled ?? false),
  };
}

export function mapGroup(raw: any): Group {
  return {
    name: raw?.name ?? '',
    groupName: raw?.groupName ?? raw?.group_name ?? '',
    gid: Number(raw?.gid ?? 0),
    members: Array.isArray(raw?.members) ? raw.members : [],
    systemGroup: Boolean(raw?.systemGroup ?? raw?.system_group ?? false),
  };
}

export function mapUserPreferences(raw: any): UserPreferences {
  const dash = raw?.dashboard ?? {};
  const rawLayout = Array.isArray(dash.layout) ? dash.layout : [];
  return {
    dashboard: {
      columnCount: Number(dash.columnCount ?? dash.column_count ?? 3) || 3,
      layout: rawLayout.map((w: any) => {
        const item: any = {
          id: String(w?.id ?? ''),
          type: String(w?.type ?? ''),
          lane: Number(w?.lane ?? 0),
        };
        if (typeof w?.w === 'number' && w.w > 0 && typeof w?.h === 'number' && w.h > 0) {
          item.x = Number(w?.x ?? 0);
          item.y = Number(w?.y ?? 0);
          item.w = Number(w.w);
          item.h = Number(w.h);
        }
        return item;
      }),
    },
    custom: raw?.custom && typeof raw.custom === 'object' ? raw.custom : {},
  };
}

export function mapPrerequisite(raw: any): Prerequisite {
  return {
    name: raw?.name ?? '',
    displayName: raw?.displayName ?? raw?.display_name ?? '',
    category: raw?.category ?? 'STORAGE',
    kind: raw?.kind ?? 'BINARY',
    binaryOrPath: raw?.binaryOrPath ?? raw?.binary_or_path ?? '',
    status: raw?.status ?? 'MISSING',
    version: raw?.version ?? '',
    details: raw?.details ?? '',
    installHint: raw?.installHint ?? raw?.install_hint ?? '',
    requiredBy: Array.isArray(raw?.requiredBy ?? raw?.required_by)
      ? (raw.requiredBy ?? raw.required_by)
      : [],
    fallbackMode: Boolean(raw?.fallbackMode ?? raw?.fallback_mode ?? false),
    checkedTime: raw?.checkedTime ?? raw?.checked_time ?? undefined,
  };
}

export function mapLinuxFlavor(raw: any): LinuxFlavor | undefined {
  if (!raw) return undefined;
  return {
    id: raw.id ?? '',
    name: raw.name ?? '',
    prettyName: raw.prettyName ?? raw.pretty_name ?? raw.name ?? '',
    versionId: raw.versionId ?? raw.version_id ?? '',
    packageManager: raw.packageManager ?? raw.package_manager ?? '',
    installCommandTemplate: raw.installCommandTemplate ?? raw.install_command_template ?? '',
  };
}

export function mapDiscoveredPool(raw: any): DiscoveredPool {
  const poolName = String(raw?.poolName ?? raw?.pool_name ?? '').replace(/^zfsPools\//, '').trim();
  let mountpoint = String(raw?.mountpoint ?? '').trim();
  if (mountpoint) {
    mountpoint = mountpoint.replace(/\/zfsPools\//g, '/').replace(/^\/zfsPools/, '');
  }
  let datasetPath = String(raw?.datasetPath ?? raw?.dataset_path ?? '').trim();
  if (datasetPath) {
    datasetPath = datasetPath.replace(/^zfsPools\//, '');
  }
  return {
    poolName,
    hasNasSystem: Boolean(raw?.hasNasSystem ?? raw?.has_nas_system ?? false),
    configVersion: raw?.configVersion ?? raw?.config_version ?? '1.0',
    lastModified: raw?.lastModified ?? raw?.last_modified ?? '',
    isImported: Boolean(raw?.isImported ?? raw?.is_imported ?? true),
    datasetPath,
    mountpoint,
  };
}

export function mapSystemConfig(raw: any): SystemConfig {
  const pools = (raw?.discoveredPools ?? raw?.discovered_pools ?? []).map(mapDiscoveredPool);
  const rawMain = String(raw?.mainPool ?? raw?.main_pool ?? '').replace(/^zfsPools\//, '').trim();
  return {
    mainPool: rawMain,
    systemDataset: raw?.systemDataset ?? raw?.system_dataset ?? '',
    systemMountpoint: raw?.systemMountpoint ?? raw?.system_mountpoint ?? '',
    isInitialized: Boolean(raw?.isInitialized ?? raw?.is_initialized ?? false),
    enabledModules: Array.isArray(raw?.enabledModules ?? raw?.enabled_modules)
      ? (raw.enabledModules ?? raw.enabled_modules)
      : ['zfs'],
    configFilePath: raw?.configFilePath ?? raw?.config_file_path ?? '',
    autoDiscover: Boolean(raw?.autoDiscover ?? raw?.auto_discover ?? true),
    discoveredPools: pools,
    webdavPort:
      raw?.webdavPort !== undefined || raw?.webdav_port !== undefined
        ? Number(raw?.webdavPort ?? raw?.webdav_port)
        : undefined,
    httpsPort:
      raw?.httpsPort !== undefined || raw?.https_port !== undefined
        ? Number(raw?.httpsPort ?? raw?.https_port)
        : undefined,
  };
}

export function mapSystemTelemetry(raw: any): SystemTelemetry {
  const cpu = raw?.cpu ?? {};
  const mem = raw?.memory ?? {};
  const host = raw?.host ?? {};
  const network = Array.isArray(raw?.network) ? raw.network : [];
  const diskIo = Array.isArray(raw?.diskIo ?? raw?.disk_io) ? (raw.diskIo ?? raw.disk_io) : [];
  const zpoolIo = Array.isArray(raw?.zpoolIo ?? raw?.zpool_io) ? (raw.zpoolIo ?? raw.zpool_io) : [];

  return {
    cpu: {
      model: cpu.model ?? '',
      physicalCores: Number(cpu.physicalCores ?? cpu.physical_cores ?? 0),
      logicalCores: Number(cpu.logicalCores ?? cpu.logical_cores ?? 0),
      usagePercent: Number(cpu.usagePercent ?? cpu.usage_percent ?? 0),
      load1: Number(cpu.load1 ?? 0),
      load5: Number(cpu.load5 ?? 0),
      load15: Number(cpu.load15 ?? 0),
      temperatureCelsius: Number(cpu.temperatureCelsius ?? cpu.temperature_celsius ?? 0),
      coreTemperatures: Array.isArray(cpu.coreTemperatures ?? cpu.core_temperatures)
        ? (cpu.coreTemperatures ?? cpu.core_temperatures).map(Number)
        : [],
      packageTemperatures: Array.isArray(cpu.packageTemperatures ?? cpu.package_temperatures)
        ? (cpu.packageTemperatures ?? cpu.package_temperatures).map(Number)
        : [],
    },
    memory: {
      totalBytes: normalizeInt64(mem.totalBytes ?? mem.total_bytes),
      freeBytes: normalizeInt64(mem.freeBytes ?? mem.free_bytes),
      availableBytes: normalizeInt64(mem.availableBytes ?? mem.available_bytes),
      usedBytes: normalizeInt64(mem.usedBytes ?? mem.used_bytes),
      zfsArcBytes: normalizeInt64(mem.zfsArcBytes ?? mem.zfs_arc_bytes),
      zfsArcMaxBytes: normalizeInt64(mem.zfsArcMaxBytes ?? mem.zfs_arc_max_bytes),
      buffersBytes: normalizeInt64(mem.buffersBytes ?? mem.buffers_bytes),
      cachedBytes: normalizeInt64(mem.cachedBytes ?? mem.cached_bytes),
      servicesBytes: normalizeInt64(mem.servicesBytes ?? mem.services_bytes),
    },
    host: {
      hostname: host.hostname ?? '',
      osName: host.osName ?? host.os_name ?? '',
      osVersion: host.osVersion ?? host.os_version ?? '',
      kernelVersion: host.kernelVersion ?? host.kernel_version ?? '',
      architecture: host.architecture ?? '',
      uptimeSeconds: normalizeInt64(host.uptimeSeconds ?? host.uptime_seconds),
      motherboardVendor: host.motherboardVendor ?? host.motherboard_vendor ?? '',
      motherboardName: host.motherboardName ?? host.motherboard_name ?? '',
      motherboardVersion: host.motherboardVersion ?? host.motherboard_version ?? '',
      biosVendor: host.biosVendor ?? host.bios_vendor ?? '',
      biosVersion: host.biosVersion ?? host.bios_version ?? '',
      biosDate: host.biosDate ?? host.bios_date ?? '',
      gpus: Array.isArray(host.gpus) ? host.gpus : [],
    },
    network: network.map((n: any) => ({
      name: n.name ?? '',
      ipAddresses: Array.isArray(n.ipAddresses ?? n.ip_addresses) ? (n.ipAddresses ?? n.ip_addresses) : [],
      macAddress: n.macAddress ?? n.mac_address ?? '',
      isUp: Boolean(n.isUp ?? n.is_up),
      speedMbps: normalizeInt64(n.speedMbps ?? n.speed_mbps),
      rxBytes: normalizeInt64(n.rxBytes ?? n.rx_bytes),
      txBytes: normalizeInt64(n.txBytes ?? n.tx_bytes),
      rxRateBytesPerSec: normalizeInt64(n.rxRateBytesPerSec ?? n.rx_rate_bytes_per_sec),
      txRateBytesPerSec: normalizeInt64(n.txRateBytesPerSec ?? n.tx_rate_bytes_per_sec),
      isDefault: Boolean(n.isDefault ?? n.is_default),
      isBridge: Boolean(n.isBridge ?? n.is_bridge),
    })),
    sensors: raw?.sensors ? {
      lmSensorsInstalled: Boolean(raw.sensors.lmSensorsInstalled ?? raw.sensors.lm_sensors_installed),
      powerMeter: raw.sensors.powerMeter ?? raw.sensors.power_meter ? {
        deviceName: (raw.sensors.powerMeter ?? raw.sensors.power_meter).deviceName ?? (raw.sensors.powerMeter ?? raw.sensors.power_meter).device_name ?? '',
        adapter: (raw.sensors.powerMeter ?? raw.sensors.power_meter).adapter ?? '',
        powerWatts: Number((raw.sensors.powerMeter ?? raw.sensors.power_meter).powerWatts ?? (raw.sensors.powerMeter ?? raw.sensors.power_meter).power_watts ?? 0),
        intervalSeconds: Number((raw.sensors.powerMeter ?? raw.sensors.power_meter).intervalSeconds ?? (raw.sensors.powerMeter ?? raw.sensors.power_meter).interval_seconds ?? 0),
      } : null,
      gpus: Array.isArray(raw.sensors.gpus) ? raw.sensors.gpus.map((g: any) => ({
        index: Number(g.index ?? 0),
        name: g.name ?? '',
        driverVersion: g.driverVersion ?? g.driver_version ?? '',
        temperatureCelsius: Number(g.temperatureCelsius ?? g.temperature_celsius ?? 0),
        utilizationPercent: Number(g.utilizationPercent ?? g.utilization_percent ?? 0),
        memoryUsedBytes: normalizeInt64(g.memoryUsedBytes ?? g.memory_used_bytes),
        memoryTotalBytes: normalizeInt64(g.memoryTotalBytes ?? g.memory_total_bytes),
        powerWatts: Number(g.powerWatts ?? g.power_watts ?? 0),
        powerCapWatts: Number(g.powerCapWatts ?? g.power_cap_watts ?? 0),
        fanSpeedPercent: Number(g.fanSpeedPercent ?? g.fan_speed_percent ?? 0),
        vendor: g.vendor ?? 'NVIDIA',
        memoryUtilizationPercent: Number(g.memoryUtilizationPercent ?? g.memory_utilization_percent ?? 0),
        encoderUtilizationPercent: Number(g.encoderUtilizationPercent ?? g.encoder_utilization_percent ?? 0),
        decoderUtilizationPercent: Number(g.decoderUtilizationPercent ?? g.decoder_utilization_percent ?? 0),
        clockGraphicsMhz: Number(g.clockGraphicsMhz ?? g.clock_graphics_mhz ?? 0),
        clockMemoryMhz: Number(g.clockMemoryMhz ?? g.clock_memory_mhz ?? 0),
        pciBusId: g.pciBusId ?? g.pci_bus_id ?? '',
        processes: Array.isArray(g.processes) ? g.processes.map((p: any) => ({
          pid: Number(p.pid ?? 0),
          name: p.name ?? '',
          processType: p.processType ?? p.process_type ?? 'C',
          memoryUsedBytes: normalizeInt64(p.memoryUsedBytes ?? p.memory_used_bytes),
        })) : [],
      })) : [],
      temperatures: Array.isArray(raw.sensors.temperatures) ? raw.sensors.temperatures.map((t: any) => ({
        chip: t.chip ?? '',
        adapter: t.adapter ?? '',
        label: t.label ?? '',
        category: t.category ?? 'SYSTEM',
        currentValue: Number(t.currentValue ?? t.current_value ?? 0),
        averageValue: t.averageValue !== undefined ? Number(t.averageValue) : (t.average_value !== undefined ? Number(t.average_value) : undefined),
        unit: t.unit ?? '°C',
        highThreshold: Number(t.highThreshold ?? t.high_threshold ?? 0),
        critThreshold: Number(t.critThreshold ?? t.crit_threshold ?? 0),
        alarm: Boolean(t.alarm),
        cores: Array.isArray(t.cores) ? t.cores.map((c: any) => ({
          label: c.label ?? '',
          currentValue: Number(c.currentValue ?? c.current_value ?? 0),
          highThreshold: c.highThreshold !== undefined ? Number(c.highThreshold) : (c.high_threshold !== undefined ? Number(c.high_threshold) : undefined),
          critThreshold: c.critThreshold !== undefined ? Number(c.critThreshold) : (c.crit_threshold !== undefined ? Number(c.crit_threshold) : undefined),
        })) : undefined,
      })) : [],
      fans: Array.isArray(raw.sensors.fans) ? raw.sensors.fans.map((f: any) => ({
        chip: f.chip ?? '',
        adapter: f.adapter ?? '',
        label: f.label ?? '',
        category: f.category ?? 'FAN',
        currentValue: Number(f.currentValue ?? f.current_value ?? 0),
        unit: f.unit ?? 'RPM',
        highThreshold: Number(f.highThreshold ?? f.high_threshold ?? 0),
        critThreshold: Number(f.critThreshold ?? f.crit_threshold ?? 0),
        alarm: Boolean(f.alarm),
      })) : [],
    } : undefined,
    diskIo: diskIo.map((d: any) => ({
      name: d.name ?? '',
      readBytes: normalizeInt64(d.readBytes ?? d.read_bytes),
      writeBytes: normalizeInt64(d.writeBytes ?? d.write_bytes),
      readRateBytesPerSec: normalizeInt64(d.readRateBytesPerSec ?? d.read_rate_bytes_per_sec),
      writeRateBytesPerSec: normalizeInt64(d.writeRateBytesPerSec ?? d.write_rate_bytes_per_sec),
      readIops: normalizeInt64(d.readIops ?? d.read_iops),
      writeIops: normalizeInt64(d.writeIops ?? d.write_iops),
      ioInProgress: normalizeInt64(d.ioInProgress ?? d.io_in_progress),
      utilizationPercent: Number(d.utilizationPercent ?? d.utilization_percent ?? 0),
    })),
    zpoolIo: zpoolIo.map((z: any) => ({
      poolName: z.poolName ?? z.pool_name ?? '',
      readBytes: normalizeInt64(z.readBytes ?? z.read_bytes),
      writeBytes: normalizeInt64(z.writeBytes ?? z.write_bytes),
      readRateBytesPerSec: normalizeInt64(z.readRateBytesPerSec ?? z.read_rate_bytes_per_sec),
      writeRateBytesPerSec: normalizeInt64(z.writeRateBytesPerSec ?? z.write_rate_bytes_per_sec),
      readIops: normalizeInt64(z.readIops ?? z.read_iops),
      writeIops: normalizeInt64(z.writeIops ?? z.write_iops),
      waitQueue: normalizeInt64(z.waitQueue ?? z.wait_queue),
      activeQueue: normalizeInt64(z.activeQueue ?? z.active_queue),
    })),
  };
}

export function mapDiskPartition(raw: any): DiskPartition {
  if (!raw) return { name: '', devicePath: '', sizeBytes: 0, fstype: '', mountpoint: '', label: '', owningZfsPool: '', aliases: [] };
  return {
    name: raw.name ?? '',
    devicePath: raw.devicePath ?? raw.device_path ?? '',
    sizeBytes: normalizeInt64(raw.sizeBytes ?? raw.size_bytes),
    fstype: raw.fstype ?? '',
    mountpoint: raw.mountpoint ?? '',
    label: raw.label ?? '',
    owningZfsPool: raw.owningZfsPool ?? raw.owning_zfs_pool ?? '',
    aliases: Array.isArray(raw.aliases) ? raw.aliases : [],
    isSystem: Boolean(raw.isSystem ?? raw.is_system),
  };
}

export function mapSmartParameter(raw: any): SmartParameter {
  return {
    id: Number(raw?.id ?? 0),
    name: raw?.name ?? '',
    value: String(raw?.value ?? ''),
    worst: String(raw?.worst ?? ''),
    threshold: String(raw?.threshold ?? ''),
    rawValue: String(raw?.rawValue ?? raw?.raw_value ?? ''),
    status: raw?.status ?? 'OK',
    type: raw?.type ?? '',
    description: raw?.description ?? '',
  };
}

export function mapDisk(raw: any): Disk {
  if (!raw) {
    return {
      name: '',
      diskId: '',
      devicePath: '',
      sizeBytes: 0,
      model: '',
      serial: '',
      vendor: '',
      transport: '',
      rotational: false,
      type: 'SSD',
      firmwareRev: '',
      state: '',
      removable: false,
      logicalBlockSize: 512,
      physicalBlockSize: 512,
      temperatureCelsius: 0,
      smartStatus: 'UNKNOWN',
      healthPercentage: -1,
      owningZfsPool: '',
      partitions: [],
      aliases: [],
      smartParameters: [],
      powerOnHours: 0,
      powerCycleCount: 0,
      unsafeShutdowns: 0,
      mediaErrors: 0,
      totalBytesRead: 0,
      totalBytesWritten: 0,
      reallocatedSectors: 0,
      pendingSectors: 0,
    };
  }
  const parts = Array.isArray(raw.partitions) ? raw.partitions.map(mapDiskPartition) : [];
  const smartParams = Array.isArray(raw.smartParameters ?? raw.smart_parameters)
    ? (raw.smartParameters ?? raw.smart_parameters).map(mapSmartParameter)
    : [];
  return {
    name: raw.name ?? '',
    diskId: raw.diskId ?? raw.disk_id ?? '',
    devicePath: raw.devicePath ?? raw.device_path ?? '',
    sizeBytes: normalizeInt64(raw.sizeBytes ?? raw.size_bytes),
    model: raw.model ?? '',
    serial: raw.serial ?? '',
    vendor: raw.vendor ?? '',
    transport: raw.transport ?? '',
    rotational: Boolean(raw.rotational),
    type: raw.type ?? 'SSD',
    firmwareRev: raw.firmwareRev ?? raw.firmware_rev ?? '',
    state: raw.state ?? '',
    removable: Boolean(raw.removable),
    logicalBlockSize: normalizeInt64(raw.logicalBlockSize ?? raw.logical_block_size) || 512,
    physicalBlockSize: normalizeInt64(raw.physicalBlockSize ?? raw.physical_block_size) || 512,
    temperatureCelsius: Number(raw.temperatureCelsius ?? raw.temperature_celsius ?? 0),
    smartStatus: raw.smartStatus ?? raw.smart_status ?? 'UNKNOWN',
    healthPercentage: Number(raw.healthPercentage ?? raw.health_percentage ?? -1),
    owningZfsPool: raw.owningZfsPool ?? raw.owning_zfs_pool ?? '',
    partitions: parts,
    aliases: Array.isArray(raw.aliases) ? raw.aliases : [],
    smartParameters: smartParams,
    powerOnHours: normalizeInt64(raw.powerOnHours ?? raw.power_on_hours),
    powerCycleCount: normalizeInt64(raw.powerCycleCount ?? raw.power_cycle_count),
    unsafeShutdowns: normalizeInt64(raw.unsafeShutdowns ?? raw.unsafe_shutdowns),
    mediaErrors: normalizeInt64(raw.mediaErrors ?? raw.media_errors),
    totalBytesRead: normalizeInt64(raw.totalBytesRead ?? raw.total_bytes_read),
    totalBytesWritten: normalizeInt64(raw.totalBytesWritten ?? raw.total_bytes_written),
    reallocatedSectors: normalizeInt64(raw.reallocatedSectors ?? raw.reallocated_sectors),
    pendingSectors: normalizeInt64(raw.pendingSectors ?? raw.pending_sectors),
    isSystem: Boolean(raw.isSystem ?? raw.is_system),
  };
}

export function mapZfsVdev(raw: any): ZfsVdev {
  return {
    name: raw?.name ?? '',
    type: raw?.type ?? 'data',
    layout: raw?.layout ?? '',
    state: raw?.state ? String(raw.state).trim() : 'OFFLINE',
    path: raw?.path ?? '',
    readErrors: raw?.readErrors ?? raw?.read_errors ?? '0',
    writeErrors: raw?.writeErrors ?? raw?.write_errors ?? '0',
    checksumErrors: raw?.checksumErrors ?? raw?.checksum_errors ?? '0',
    children: Array.isArray(raw?.children) ? raw.children.map(mapZfsVdev) : [],
  };
}

export function mapZfsPool(raw: any): ZfsPool {
  const rawName = String(raw?.name ?? '');
  const cleanId = rawName.replace(/^zfsPools\//, '').trim();
  const rawPoolName = String(raw?.poolName ?? raw?.pool_name ?? '').replace(/^zfsPools\//, '').trim();
  const poolName = rawPoolName || cleanId;
  let mountpoint = String(raw?.mountpoint ?? '').trim();
  if (!mountpoint || mountpoint === 'none' || mountpoint === 'legacy') {
    mountpoint = poolName ? `/mnt/${poolName}` : '';
  } else {
    mountpoint = mountpoint.replace(/\/zfsPools\//g, '/').replace(/^\/zfsPools/, '');
  }

  return {
    name: rawName || (poolName ? `zfsPools/${poolName}` : ''),
    poolName,
    state: raw?.state ? String(raw.state).trim() : 'OFFLINE',
    sizeBytes: normalizeInt64(raw?.sizeBytes ?? raw?.size_bytes),
    allocatedBytes: normalizeInt64(raw?.allocatedBytes ?? raw?.allocated_bytes),
    freeBytes: normalizeInt64(raw?.freeBytes ?? raw?.free_bytes),
    fragmentationPercent: Number(raw?.fragmentationPercent ?? raw?.fragmentation_percent ?? 0),
    capacityPercent: Number(raw?.capacityPercent ?? raw?.capacity_percent ?? 0),
    dedupRatio: Number(raw?.dedupRatio ?? raw?.dedup_ratio ?? 1.0),
    vdevLayout: raw?.vdevLayout ?? raw?.vdev_layout ?? 'mirror',
    devices: Array.isArray(raw?.devices) ? raw.devices : [],
    mountpoint,
    compression: raw?.compression ?? 'lz4',
    lastScrubStatus: raw?.lastScrubStatus ?? raw?.last_scrub_status ?? '',
    healthDetails: raw?.healthDetails ?? raw?.health_details ?? '',
    sync: raw?.sync ?? 'standard',
    autotrim: raw?.autotrim ?? 'off',
    vdevs: Array.isArray(raw?.vdevs) ? raw.vdevs.map(mapZfsVdev) : [],
  };
}

export function mapZfsDataset(raw: any): ZfsDataset {
  let mountpoint = String(raw?.mountpoint ?? '').trim();
  if (mountpoint) {
    mountpoint = mountpoint.replace(/\/zfsPools\//g, '/').replace(/^\/zfsPools/, '');
  }
  let datasetPath = String(raw?.datasetPath ?? raw?.dataset_path ?? '').trim();
  if (datasetPath) {
    datasetPath = datasetPath.replace(/^zfsPools\//, '');
  }
  return {
    name: raw?.name ?? '',
    datasetPath,
    mountpoint,
    usedBytes: normalizeInt64(raw?.usedBytes ?? raw?.used_bytes),
    availableBytes: normalizeInt64(raw?.availableBytes ?? raw?.available_bytes),
    referencedBytes: normalizeInt64(raw?.referencedBytes ?? raw?.referenced_bytes),
    quotaBytes: normalizeInt64(raw?.quotaBytes ?? raw?.quota_bytes),
    compression: raw?.compression ?? 'lz4',
    readonly: Boolean(raw?.readonly ?? false),
    atime: Boolean(raw?.atime ?? false),
    recordsize: raw?.recordsize ?? '128K',
    snapshotsCount: Number(raw?.snapshotsCount ?? raw?.snapshots_count ?? 0),
    lastSnapshot: raw?.lastSnapshot ?? raw?.last_snapshot ?? '',
    sync: raw?.sync ?? 'standard',
    reservationBytes: normalizeInt64(raw?.reservationBytes ?? raw?.reservation_bytes),
    dedup: Boolean(raw?.dedup ?? false),
  };
}

export function mapZfsVolume(raw: any): ZfsVolume {
  return {
    name: raw?.name ?? '',
    volumePath: raw?.volumePath ?? raw?.volume_path ?? '',
    devicePath: raw?.devicePath ?? raw?.device_path ?? '',
    sizeBytes: normalizeInt64(raw?.sizeBytes ?? raw?.size_bytes),
    usedBytes: normalizeInt64(raw?.usedBytes ?? raw?.used_bytes),
    volblocksize: raw?.volblocksize ?? '16K',
    compression: raw?.compression ?? 'lz4',
    thinProvisioned: Boolean(raw?.thinProvisioned ?? raw?.thin_provisioned ?? false),
    sync: raw?.sync ?? 'standard',
    readonly: Boolean(raw?.readonly ?? false),
    dedup: Boolean(raw?.dedup ?? false),
  };
}

export function mapVirtualMachineDisk(raw: any): VirtualMachineDisk {
  return {
    id: raw?.id ?? '',
    bus: raw?.bus ?? 'scsi',
    diskPath: raw?.diskPath ?? raw?.disk_path ?? '',
    sizeBytes: normalizeInt64(raw?.sizeBytes ?? raw?.size_bytes),
    cacheMode: raw?.cacheMode ?? raw?.cache_mode ?? 'none',
    discard: Boolean(raw?.discard ?? true),
    iothread: Boolean(raw?.iothread ?? true),
    readOnly: Boolean(raw?.readOnly ?? raw?.read_only ?? false),
    ssdEmulation: Boolean(raw?.ssdEmulation ?? raw?.ssd_emulation ?? false),
    backup: Boolean(raw?.backup ?? true),
    iopsLimitRead: normalizeInt64(raw?.iopsLimitRead ?? raw?.iops_limit_read),
    iopsLimitWrite: normalizeInt64(raw?.iopsLimitWrite ?? raw?.iops_limit_write),
    mbpsLimitRead: normalizeInt64(raw?.mbpsLimitRead ?? raw?.mbps_limit_read),
    mbpsLimitWrite: normalizeInt64(raw?.mbpsLimitWrite ?? raw?.mbps_limit_write),
  };
}

export function mapVirtualMachineNetworkInterface(raw: any): VirtualMachineNetworkInterface {
  return {
    id: raw?.id ?? '',
    model: raw?.model ?? 'virtio',
    bridge: raw?.bridge ?? 'virbr0',
    vlanTag: Number(raw?.vlanTag ?? raw?.vlan_tag ?? 0),
    macAddress: raw?.macAddress ?? raw?.mac_address ?? '',
    rateLimitMbps: normalizeInt64(raw?.rateLimitMbps ?? raw?.rate_limit_mbps),
    disconnected: Boolean(raw?.disconnected ?? false),
    firewall: Boolean(raw?.firewall ?? true),
  };
}

export function mapVirtualMachineCloudInit(raw: any): VirtualMachineCloudInit {
  if (!raw) return {};
  return {
    user: raw?.user ?? '',
    password: raw?.password ?? '',
    sshPublicKeys: Array.isArray(raw?.sshPublicKeys ?? raw?.ssh_public_keys)
      ? (raw?.sshPublicKeys ?? raw?.ssh_public_keys)
      : [],
    ipConfig: raw?.ipConfig ?? raw?.ip_config ?? '',
    dnsNameservers: raw?.dnsNameservers ?? raw?.dns_nameservers ?? '',
    dnsSearch: raw?.dnsSearch ?? raw?.dns_search ?? '',
    customUserData: raw?.customUserData ?? raw?.custom_user_data ?? '',
  };
}

export function mapVirtualMachineSnapshot(raw: any): VirtualMachineSnapshot {
  return {
    name: raw?.name ?? '',
    snapshotId: raw?.snapshotId ?? raw?.snapshot_id ?? '',
    description: raw?.description ?? '',
    createTime: raw?.createTime ?? raw?.create_time ?? '',
    includeRam: Boolean(raw?.includeRam ?? raw?.include_ram ?? false),
    parentSnapshot: raw?.parentSnapshot ?? raw?.parent_snapshot ?? '',
    vmState: raw?.vmState ?? raw?.vm_state ?? 'STOPPED',
  };
}

export function mapVirtualMachine(raw: any): VirtualMachine {
  const disks = Array.isArray(raw?.disks) ? raw.disks.map(mapVirtualMachineDisk) : [];
  const ifaces = Array.isArray(raw?.networkInterfaces ?? raw?.network_interfaces)
    ? (raw.networkInterfaces ?? raw.network_interfaces).map(mapVirtualMachineNetworkInterface)
    : [];
  return {
    name: raw?.name ?? '',
    vmName: raw?.vmName ?? raw?.vm_name ?? '',
    uuid: raw?.uuid ?? '',
    state: raw?.state ?? 'STOPPED',
    vcpus: Number(raw?.vcpus ?? 2),
    memoryMib: normalizeInt64(raw?.memoryMib ?? raw?.memory_mib),
    diskPath: raw?.diskPath ?? raw?.disk_path ?? '',
    diskSizeGib: normalizeInt64(raw?.diskSizeGib ?? raw?.disk_size_gib),
    isoImage: raw?.isoImage ?? raw?.iso_image ?? '',
    cdromIsoImage: raw?.cdromIsoImage ?? raw?.cdrom_iso_image ?? '',
    networkBridge: raw?.networkBridge ?? raw?.network_bridge ?? 'virbr0',
    vncPort: Number(raw?.vncPort ?? raw?.vnc_port ?? 0),
    vncDisplay: raw?.vncDisplay ?? raw?.vnc_display ?? '',
    autostart: Boolean(raw?.autostart ?? false),
    osVariant: raw?.osVariant ?? raw?.os_variant ?? '',
    description: raw?.description ?? '',

    sockets: Number(raw?.sockets ?? 1),
    cores: Number(raw?.cores ?? (raw?.vcpus ?? 2)),
    cpuType: raw?.cpuType ?? raw?.cpu_type ?? 'host',
    cpuUnits: Number(raw?.cpuUnits ?? raw?.cpu_units ?? 1024),
    cpuLimit: Number(raw?.cpuLimit ?? raw?.cpu_limit ?? 0),
    numa: Boolean(raw?.numa ?? false),
    balloonMinMib: normalizeInt64(raw?.balloonMinMib ?? raw?.balloon_min_mib),
    hugepages: raw?.hugepages ?? 'off',
    machineType: raw?.machineType ?? raw?.machine_type ?? 'q35',
    biosType: raw?.biosType ?? raw?.bios_type ?? 'seabios',
    tpmVersion: raw?.tpmVersion ?? raw?.tpm_version ?? 'none',
    secureBoot: Boolean(raw?.secureBoot ?? raw?.secure_boot ?? false),

    disks,
    cdroms: (raw?.cdroms ?? []).map((c: any) => ({
      id: c.id ?? '',
      bus: c.bus ?? 'sata',
      isoPath: c.isoPath ?? c.iso_path ?? '',
      bootable: Boolean(c.bootable ?? false),
    })),
    networkInterfaces: ifaces,
    cloudInit: mapVirtualMachineCloudInit(raw?.cloudInit ?? raw?.cloud_init),

    agentEnabled: Boolean(raw?.agentEnabled ?? raw?.agent_enabled ?? false),
    agentRunning: Boolean(raw?.agentRunning ?? raw?.agent_running ?? false),
    guestIpAddresses: Array.isArray(raw?.guestIpAddresses ?? raw?.guest_ip_addresses)
      ? (raw.guestIpAddresses ?? raw.guest_ip_addresses)
      : [],
    guestOsName: raw?.guestOsName ?? raw?.guest_os_name ?? '',
    guestCpuPercent: Number(raw?.guestCpuPercent ?? raw?.guest_cpu_percent ?? 0),
    guestMemoryUsedMib: normalizeInt64(raw?.guestMemoryUsedMib ?? raw?.guest_memory_used_mib),
    netRxRate: normalizeInt64(raw?.netRxRate ?? raw?.net_rx_rate ?? 0),
    netTxRate: normalizeInt64(raw?.netTxRate ?? raw?.net_tx_rate ?? 0),
    netRxBytes: normalizeInt64(raw?.netRxBytes ?? raw?.net_rx_bytes ?? 0),
    netTxBytes: normalizeInt64(raw?.netTxBytes ?? raw?.net_tx_bytes ?? 0),

    startupDelaySeconds: Number(raw?.startupDelaySeconds ?? raw?.startup_delay_seconds ?? 0),
    bootOrder: raw?.bootOrder ?? raw?.boot_order ?? '',
    watchdogModel: raw?.watchdogModel ?? raw?.watchdog_model ?? 'none',
    watchdogAction: raw?.watchdogAction ?? raw?.watchdog_action ?? 'reset',
    displayType: raw?.displayType ?? raw?.display_type ?? 'virtio-gpu',
    isTemplate: Boolean(raw?.isTemplate ?? raw?.is_template ?? false),
    qemuCommandlineArgs: Array.isArray(raw?.qemuCommandlineArgs ?? raw?.qemu_commandline_args)
      ? (raw.qemuCommandlineArgs ?? raw.qemu_commandline_args)
      : [],
    serialConsoleUrl: raw?.serialConsoleUrl ?? raw?.serial_console_url ?? '',
  };
}

export function mapDockerContainer(raw: any): DockerContainer {
  return {
    name: raw?.name ?? '',
    containerId: raw?.containerId ?? raw?.container_id ?? '',
    containerName: raw?.containerName ?? raw?.container_name ?? '',
    image: raw?.image ?? '',
    state: raw?.state ?? 'STOPPED',
    statusText: raw?.statusText ?? raw?.status_text ?? '',
    ports: Array.isArray(raw?.ports) ? raw.ports : [],
    volumes: Array.isArray(raw?.volumes) ? raw.volumes : [],
    environment: Array.isArray(raw?.environment) ? raw.environment : [],
    restartPolicy: raw?.restartPolicy ?? raw?.restart_policy ?? 'unless-stopped',
    networkMode: raw?.networkMode ?? raw?.network_mode ?? 'bridge',
    cpuPercent: Number(raw?.cpuPercent ?? raw?.cpu_percent ?? 0),
    memoryUsageMib: normalizeInt64(raw?.memoryUsageMib ?? raw?.memory_usage_mib),
    createdAt: raw?.createdAt ?? raw?.created_at ?? '',
    memoryLimitMib: normalizeInt64(raw?.memoryLimitMib ?? raw?.memory_limit_mib),
    command: Array.isArray(raw?.command) ? raw.command : [],
    privileged: Boolean(raw?.privileged ?? false),
    composeYaml: raw?.composeYaml ?? raw?.compose_yaml ?? '',
  };
}

export function mapDockerApp(raw: any): DockerApp {
  const containers: DockerAppContainer[] = (raw?.containers ?? []).map((c: any) => ({
    containerId: c.containerId ?? c.container_id ?? '',
    name: c.name ?? '',
    serviceName: c.serviceName ?? c.service_name ?? '',
    image: c.image ?? '',
    state: c.state ?? '',
    status: c.status ?? '',
    cpuPercent: Number(c.cpuPercent ?? c.cpu_percent ?? 0),
    memoryMib: normalizeInt64(c.memoryMib ?? c.memory_mib ?? 0),
    ports: c.ports ?? [],
    createdAt: c.createdAt ?? c.created_at ?? '',
    netRxBytes: normalizeInt64(c.netRxBytes ?? c.net_rx_bytes ?? 0),
    netTxBytes: normalizeInt64(c.netTxBytes ?? c.net_tx_bytes ?? 0),
    netRxRate: normalizeInt64(c.netRxRate ?? c.net_rx_rate ?? 0),
    netTxRate: normalizeInt64(c.netTxRate ?? c.net_tx_rate ?? 0),
  }));

  return {
    name: raw?.name ?? '',
    appId: raw?.appId ?? raw?.app_id ?? '',
    title: raw?.title ?? '',
    state: raw?.state ?? 'STOPPED',
    statusText: raw?.statusText ?? raw?.status_text ?? '',
    autoStart: Boolean(raw?.autoStart ?? raw?.auto_start ?? false),
    composeYaml: raw?.composeYaml ?? raw?.compose_yaml ?? '',
    composeFilePath: raw?.composeFilePath ?? raw?.compose_file_path ?? '',
    services: raw?.services ?? [],
    containers,
    portMappings: raw?.portMappings ?? raw?.port_mappings ?? [],
    volumes: raw?.volumes ?? [],
    webUiUrl: resolveHostUrl(raw?.webUiUrl ?? raw?.web_ui_url ?? ''),
    portals: (raw?.portals || []).map((p: any) => ({
      name: p?.name || 'Web UI',
      url: resolveHostUrl(p?.url || ''),
      port: Number(p?.port || 0),
      protocol: p?.protocol || 'http',
      path: p?.path || '/',
    })),
    iconUrl: raw?.iconUrl ?? raw?.icon_url ?? '',
    catalogAppId: raw?.catalogAppId ?? raw?.catalog_app_id ?? '',
    catalogSource: raw?.catalogSource ?? raw?.catalog_source ?? '',
    catalogVersion: raw?.catalogVersion ?? raw?.catalog_version ?? '',
    updateAvailable: Boolean(raw?.updateAvailable ?? raw?.update_available ?? false),
    latestVersion: raw?.latestVersion ?? raw?.latest_version ?? '',
    latestImage: raw?.latestImage ?? raw?.latest_image ?? '',
    totalCpuPercent: Number(raw?.totalCpuPercent ?? raw?.total_cpu_percent ?? 0),
    totalMemoryMib: normalizeInt64(raw?.totalMemoryMib ?? raw?.total_memory_mib ?? 0),
    totalNetRxBytes: normalizeInt64(raw?.totalNetRxBytes ?? raw?.total_net_rx_bytes ?? 0),
    totalNetTxBytes: normalizeInt64(raw?.totalNetTxBytes ?? raw?.total_net_tx_bytes ?? 0),
    totalNetRxRate: normalizeInt64(raw?.totalNetRxRate ?? raw?.total_net_rx_rate ?? 0),
    totalNetTxRate: normalizeInt64(raw?.totalNetTxRate ?? raw?.total_net_tx_rate ?? 0),
    createdAt: raw?.createdAt ?? raw?.created_at ?? '',
    updatedAt: raw?.updatedAt ?? raw?.updated_at ?? '',
  };
}

export function mapLxcContainer(raw: any): LxcContainer {
  const mountPointsRaw = raw?.mountPoints ?? raw?.mount_points ?? [];
  return {
    name: raw?.name ?? '',
    containerName: raw?.containerName ?? raw?.container_name ?? '',
    state: raw?.state ?? 'STOPPED',
    distribution: raw?.distribution ?? 'debian',
    release: raw?.release ?? 'bookworm',
    architecture: raw?.architecture ?? 'amd64',
    ipv4Address: raw?.ipv4Address ?? raw?.ipv4_address ?? '',
    autostart: Boolean(raw?.autostart ?? false),
    unprivileged: Boolean(raw?.unprivileged ?? false),
    rootfsPath: raw?.rootfsPath ?? raw?.rootfs_path ?? '',
    memoryLimitMib: normalizeInt64(raw?.memoryLimitMib ?? raw?.memory_limit_mib),
    cpuCores: Number(raw?.cpuCores ?? raw?.cpu_cores ?? 1),
    templateArchive: raw?.templateArchive ?? raw?.template_archive ?? undefined,
    mountPoints: Array.isArray(mountPointsRaw)
      ? mountPointsRaw.map((mp: any) => ({
          hostPath: mp?.hostPath ?? mp?.host_path ?? '',
          containerPath: mp?.containerPath ?? mp?.container_path ?? '',
          readOnly: Boolean(mp?.readOnly ?? mp?.read_only ?? false),
        }))
      : [],
    gpuEnabled: Boolean(raw?.gpuEnabled ?? raw?.gpu_enabled ?? false),
    description: raw?.description ?? '',
    networkBridge: raw?.networkBridge ?? raw?.network_bridge ?? '',
    cpuPercent: Number(raw?.cpuPercent ?? raw?.cpu_percent ?? 0),
    memoryUsedMib: normalizeInt64(raw?.memoryUsedMib ?? raw?.memory_used_mib ?? 0),
    netRxRate: normalizeInt64(raw?.netRxRate ?? raw?.net_rx_rate ?? 0),
    netTxRate: normalizeInt64(raw?.netTxRate ?? raw?.net_tx_rate ?? 0),
    netRxBytes: normalizeInt64(raw?.netRxBytes ?? raw?.net_rx_bytes ?? 0),
    netTxBytes: normalizeInt64(raw?.netTxBytes ?? raw?.net_tx_bytes ?? 0),
    installRecipe: raw?.installRecipe ?? raw?.install_recipe ?? undefined,
    installScriptUrl: raw?.installScriptUrl ?? raw?.install_script_url ?? undefined,
    templateDownloadUrl: raw?.templateDownloadUrl ?? raw?.template_download_url ?? undefined,
    iconUrl: raw?.iconUrl ?? raw?.icon_url ?? undefined,
  };
}

export function mapLxcCatalogItem(raw: any): LxcCatalogItem {
  return {
    id: raw?.id ?? '',
    title: raw?.title ?? '',
    description: raw?.description ?? '',
    source: raw?.source ?? 'community-scripts',
    category: raw?.category ?? 'General',
    categories: Array.isArray(raw?.categories) ? raw.categories : [],
    iconUrl: raw?.iconUrl ?? raw?.icon_url ?? undefined,
    website: raw?.website ?? undefined,
    documentationUrl: raw?.documentationUrl ?? raw?.documentation_url ?? undefined,
    baseDistribution: raw?.baseDistribution ?? raw?.base_distribution ?? 'debian',
    baseRelease: raw?.baseRelease ?? raw?.base_release ?? 'bookworm',
    architecture: raw?.architecture ?? 'amd64',
    defaultCpuCores: Number(raw?.defaultCpuCores ?? raw?.default_cpu_cores ?? 1),
    defaultMemoryLimitMib: normalizeInt64(raw?.defaultMemoryLimitMib ?? raw?.default_memory_limit_mib ?? 512),
    defaultPort: raw?.defaultPort ?? raw?.default_port ? Number(raw?.defaultPort ?? raw?.default_port) : undefined,
    downloadUrl: raw?.downloadUrl ?? raw?.download_url ?? undefined,
    installScriptUrl: raw?.installScriptUrl ?? raw?.install_script_url ?? undefined,
    installRecipe: raw?.installRecipe ?? raw?.install_recipe ?? undefined,
    privilegedRequired: Boolean(raw?.privilegedRequired ?? raw?.privileged_required ?? false),
    recommendedMounts: Array.isArray(raw?.recommendedMounts ?? raw?.recommended_mounts) ? (raw?.recommendedMounts ?? raw?.recommended_mounts) : [],
    gpuRecommended: Boolean(raw?.gpuRecommended ?? raw?.gpu_recommended ?? false),
  };
}

export function mapCifsShare(raw: any): CifsShare {
  return {
    name: raw?.name ?? '',
    shareName: raw?.shareName ?? raw?.share_name ?? '',
    path: raw?.path ?? '',
    comment: raw?.comment ?? '',
    readOnly: Boolean(raw?.readOnly ?? raw?.read_only ?? false),
    guestOk: Boolean(raw?.guestOk ?? raw?.guest_ok ?? false),
    browseable: Boolean(raw?.browseable ?? true),
    validUsers: Array.isArray(raw?.validUsers ?? raw?.valid_users)
      ? (raw.validUsers ?? raw.valid_users)
      : [],
    validGroups: Array.isArray(raw?.validGroups ?? raw?.valid_groups)
      ? (raw.validGroups ?? raw.valid_groups)
      : [],
    createMask: raw?.createMask ?? raw?.create_mask ?? '0664',
    directoryMask: raw?.directoryMask ?? raw?.directory_mask ?? '0775',
    enabled: Boolean(raw?.enabled ?? true),
    readList: Array.isArray(raw?.readList ?? raw?.read_list)
      ? (raw.readList ?? raw.read_list)
      : [],
    writeList: Array.isArray(raw?.writeList ?? raw?.write_list)
      ? (raw.writeList ?? raw.write_list)
      : [],
    forceUser: raw?.forceUser ?? raw?.force_user ?? '',
    forceGroup: raw?.forceGroup ?? raw?.force_group ?? '',
    guestAccount: raw?.guestAccount ?? raw?.guest_account ?? '',
    guestOnly: Boolean(raw?.guestOnly ?? raw?.guest_only ?? false),
    forceCreateMode: raw?.forceCreateMode ?? raw?.force_create_mode ?? '',
    forceDirectoryMode: raw?.forceDirectoryMode ?? raw?.force_directory_mode ?? '',
    shadowCopy: Boolean(raw?.shadowCopy ?? raw?.shadow_copy ?? false),
    recycleBin: Boolean(raw?.recycleBin ?? raw?.recycle_bin ?? false),
  };
}

export function mapCifsGlobalConfig(raw: any): CifsGlobalConfig {
  return {
    name: raw?.name ?? 'cifsGlobalConfig',
    workgroup: raw?.workgroup ?? 'WORKGROUP',
    serverString: raw?.serverString ?? raw?.server_string ?? 'NAS Samba Server',
    security: raw?.security ?? 'user',
    mapToGuest: raw?.mapToGuest ?? raw?.map_to_guest ?? 'Bad User',
    guestAccount: raw?.guestAccount ?? raw?.guest_account ?? 'nobody',
    maxLogSize: Number(raw?.maxLogSize ?? raw?.max_log_size ?? 50),
    disableSpoolss: Boolean(raw?.disableSpoolss ?? raw?.disable_spoolss ?? true),
    fruitAapl: Boolean(raw?.fruitAapl ?? raw?.fruit_aapl ?? true),
    wsddEnabled: Boolean(raw?.wsddEnabled ?? raw?.wsdd_enabled ?? true),
  };
}

export function mapWebdavShare(raw: any): WebdavShare {
  return {
    name: raw?.name ?? '',
    shareName: raw?.shareName ?? raw?.share_name ?? '',
    path: raw?.path ?? '',
    urlPrefix: raw?.urlPrefix ?? raw?.url_prefix ?? '',
    description: raw?.description ?? '',
    readOnly: Boolean(raw?.readOnly ?? raw?.read_only ?? false),
    allowedUsers: Array.isArray(raw?.allowedUsers ?? raw?.allowed_users)
      ? (raw.allowedUsers ?? raw.allowed_users)
      : [],
    allowedGroups: Array.isArray(raw?.allowedGroups ?? raw?.allowed_groups)
      ? (raw.allowedGroups ?? raw.allowed_groups)
      : [],
    enabled: Boolean(raw?.enabled ?? true),
  };
}

// ---------------------------------------------------------------------------
// 1. HttpAuthAdapter
// ---------------------------------------------------------------------------

export class HttpAuthAdapter implements AuthPort {
  constructor(private readonly client: AipClient) {}

  async login(username: string, password: string): Promise<AuthSession> {
    const raw = await this.client.customMethod<any>('auth', 'login', {
      username,
      password,
    });
    return {
      accessToken: raw.accessToken ?? raw.access_token ?? '',
      tokenType: raw.tokenType ?? raw.token_type ?? 'Bearer',
      expiresIn: normalizeInt64(raw.expiresIn ?? raw.expires_in ?? 86400),
      user: mapUser(raw.user),
    };
  }

  async getCurrentUser(): Promise<User> {
    const raw = await this.client.get<any>('auth:me');
    return mapUser(raw);
  }

  async getUserPreferences(): Promise<UserPreferences> {
    const raw = await this.client.get<any>('auth:preferences');
    return mapUserPreferences(raw);
  }

  async updateUserPreferences(preferences: Partial<UserPreferences>): Promise<UserPreferences> {
    const raw = await this.client.put<any>('auth:preferences', preferences);
    return mapUserPreferences(raw);
  }

  logout(): void {
    this.client.setToken(null);
  }

  getToken(): string | null {
    return this.client.getToken();
  }

  setToken(token: string | null): void {
    this.client.setToken(token);
  }
}

// ---------------------------------------------------------------------------
// 1b. HttpSystemAdapter
// ---------------------------------------------------------------------------

export class HttpSystemAdapter implements SystemPort {
  constructor(private readonly client: AipClient) {}

  async getSystemConfig(): Promise<SystemConfig> {
    const raw = await this.client.get<any>('systemConfig');
    return mapSystemConfig(raw);
  }

  async updateSystemConfig(config: Partial<SystemConfig>): Promise<SystemConfig> {
    const raw = await this.client.patch<any>('systemConfig', { system_config: config });
    return mapSystemConfig(raw);
  }

  async selectMainPool(poolName: string, autoImportExisting = true): Promise<SystemConfig> {
    const raw = await this.client.customMethod<any>('systemConfig', 'selectMainPool', {
      poolName: poolName,
      autoImportExisting: autoImportExisting,
    });
    return mapSystemConfig(raw);
  }

  async discoverPools(): Promise<DiscoveredPool[]> {
    const raw = await this.client.get<any>('systemConfig:discoverPools');
    return (raw?.pools ?? []).map(mapDiscoveredPool);
  }

  async getTelemetry(): Promise<SystemTelemetry> {
    const raw = await this.client.get<any>('system/telemetry');
    return mapSystemTelemetry(raw);
  }

  async checkUpdate(forceRefresh = false, targetVersion = ''): Promise<SystemUpdateInfo> {
    const params = new URLSearchParams();
    if (forceRefresh) params.set('force_refresh', 'true');
    if (targetVersion) params.set('target_version', targetVersion);
    const qs = params.toString() ? `?${params.toString()}` : '';
    const raw = await this.client.get<any>(`system/update${qs}`);
    return {
      currentVersion: raw?.currentVersion ?? raw?.current_version ?? '',
      latestVersion: raw?.latestVersion ?? raw?.latest_version ?? '',
      updateAvailable: Boolean(raw?.updateAvailable ?? raw?.update_available ?? false),
      releaseUrl: raw?.releaseUrl ?? raw?.release_url ?? '',
      releaseNotes: raw?.releaseNotes ?? raw?.release_notes ?? '',
      publishedAt: raw?.publishedAt ?? raw?.published_at ?? '',
      downloadUrl: raw?.downloadUrl ?? raw?.download_url ?? '',
      binarySizeBytes: Number(raw?.binarySizeBytes ?? raw?.binary_size_bytes ?? 0),
      expectedSha256: raw?.expectedSha256 ?? raw?.expected_sha256 ?? '',
      currentCommit: raw?.currentCommit ?? raw?.current_commit ?? '',
      currentBuildDate: raw?.currentBuildDate ?? raw?.current_build_date ?? '',
      binaryPath: raw?.binaryPath ?? raw?.binary_path ?? '',
    };
  }

  async applyUpdate(targetVersion = '', restartService = true): Promise<ApplyUpdateResult> {
    const raw = await this.client.post<any>('system/update:apply', {
      target_version: targetVersion,
      restart_service: restartService,
    });
    return {
      success: Boolean(raw?.success ?? false),
      message: raw?.message ?? '',
      updatedVersion: raw?.updatedVersion ?? raw?.updated_version ?? '',
      previousVersion: raw?.previousVersion ?? raw?.previous_version ?? '',
      serviceRestarting: Boolean(raw?.serviceRestarting ?? raw?.service_restarting ?? false),
    };
  }
}

// ---------------------------------------------------------------------------
// 2. HttpPrerequisiteAdapter
// ---------------------------------------------------------------------------

export class HttpPrerequisiteAdapter implements PrerequisitePort {
  constructor(private readonly client: AipClient) {}

  async listPrerequisites(): Promise<Prerequisite[]> {
    const res = await this.client.get<any>('prerequisites');
    const items = res.prerequisites ?? [];
    return items.map(mapPrerequisite);
  }

  async getPrerequisite(name: string): Promise<Prerequisite> {
    const raw = await this.client.get<any>(name);
    return mapPrerequisite(raw);
  }

  async checkPrerequisites(): Promise<PrerequisiteSummary> {
    const raw = await this.client.customMethod<any>('prerequisites', 'check', {});
    const items = (raw.prerequisites ?? []).map(mapPrerequisite);
    const missingItems = (raw.missingPrerequisites ?? raw.missing_prerequisites ?? []).map(mapPrerequisite);
    const installedItems = (raw.installedPrerequisites ?? raw.installed_prerequisites ?? []).map(mapPrerequisite);
    return {
      prerequisites: items,
      installedCount: Number(raw.installedCount ?? raw.installed_count ?? installedItems.length),
      missingCount: Number(raw.missingCount ?? raw.missing_count ?? missingItems.length),
      linuxFlavor: mapLinuxFlavor(raw.linuxFlavor ?? raw.linux_flavor),
      missingPrerequisites: missingItems.length > 0 ? missingItems : items.filter((p: Prerequisite) => p.status !== 'INSTALLED'),
      installedPrerequisites: installedItems.length > 0 ? installedItems : items.filter((p: Prerequisite) => p.status === 'INSTALLED'),
      remediationScript: raw.remediationScript ?? raw.remediation_script ?? '',
      isFullyCompliant: Boolean(raw.isFullyCompliant ?? raw.is_fully_compliant ?? (missingItems.length === 0 && items.length > 0)),
    };
  }
}

// ---------------------------------------------------------------------------
// 2b. HttpDiskAdapter
// ---------------------------------------------------------------------------

export class HttpDiskAdapter implements DiskPort {
  constructor(private readonly client: AipClient) {}

  async listDisks(filter?: string): Promise<Disk[]> {
    const params: Record<string, string> = { pageSize: '100' };
    if (filter) params.filter = filter;
    const res = await this.client.get<{ disks?: any[]; nextPageToken?: string }>('disks', params);
    return (res.disks ?? []).map(mapDisk);
  }

  async getDisk(name: string): Promise<Disk> {
    const res = await this.client.get<any>(name);
    return mapDisk(res);
  }
}

// ---------------------------------------------------------------------------
// 3. HttpZfsAdapter
// ---------------------------------------------------------------------------

export class HttpZfsAdapter implements ZfsPort {
  constructor(private readonly client: AipClient) {}

  async listPools(): Promise<ZfsPool[]> {
    const res = await this.client.get<any>('zfsPools');
    const items = res.zfsPools ?? res.zfs_pools ?? [];
    return items.map(mapZfsPool);
  }

  async getPool(name: string): Promise<ZfsPool> {
    const raw = await this.client.get<any>(name);
    return mapZfsPool(raw);
  }

  async createPool(poolId: string, pool: Partial<ZfsPool>, force = false): Promise<ZfsPool> {
    const payload = {
      vdevLayout: pool.vdevLayout,
      devices: pool.devices ?? [],
      mountpoint: pool.mountpoint,
      compression: pool.compression,
      vdevs: pool.vdevs ?? [],
    };
    const raw = await this.client.post<any>('zfsPools', payload, {
      zfsPoolId: poolId,
      ...(force ? { force: true } : {}),
    });
    return mapZfsPool(raw);
  }

  async deletePool(name: string, force = false): Promise<void> {
    await this.client.delete(name, { force });
  }

  async exportPool(name: string, force = false): Promise<void> {
    await this.client.customMethod<any>(name, 'export', { force });
  }

  async importPool(poolName: string, force = true, altroot = '/mnt'): Promise<ZfsPool> {
    const raw = await this.client.post<any>('zfsPools:import', {
      pool_name: poolName,
      force,
      altroot,
    });
    return mapZfsPool(raw);
  }

  async scrubPool(name: string): Promise<ZfsPool> {
    const raw = await this.client.customMethod<any>(name, 'scrub', {});
    return mapZfsPool(raw);
  }

  async updatePool(name: string, update: Partial<ZfsPool>): Promise<ZfsPool> {
    const payload: any = {
      name,
    };
    if (update.sync !== undefined) payload.sync = update.sync;
    if (update.autotrim !== undefined) payload.autotrim = update.autotrim;
    if (update.compression !== undefined) payload.compression = update.compression;

    const raw = await this.client.patch<any>(name, payload);
    return mapZfsPool(raw);
  }

  async addVdev(
    name: string,
    req: { type: string; layout?: string; devices: string[] }
  ): Promise<ZfsPool> {
    const raw = await this.client.customMethod<any>(name, 'addVdev', req);
    return mapZfsPool(raw);
  }

  async removeVdev(name: string, device: string): Promise<ZfsPool> {
    const raw = await this.client.customMethod<any>(name, 'removeVdev', { device });
    return mapZfsPool(raw);
  }

  // Datasets
  async listDatasets(parentPoolName: string): Promise<ZfsDataset[]> {
    const res = await this.client.get<any>(`${parentPoolName}/datasets`);
    const items = res.zfsDatasets ?? res.zfs_datasets ?? [];
    return items.map(mapZfsDataset);
  }

  async getDataset(name: string): Promise<ZfsDataset> {
    const raw = await this.client.get<any>(name);
    return mapZfsDataset(raw);
  }

  async createDataset(
    parentPoolName: string,
    datasetId: string,
    dataset: Partial<ZfsDataset>
  ): Promise<ZfsDataset> {
    const payload = {
      mountpoint: dataset.mountpoint,
      quotaBytes: dataset.quotaBytes ?? 0,
      compression: dataset.compression,
      readonly: dataset.readonly,
      atime: dataset.atime,
      recordsize: dataset.recordsize,
      sync: dataset.sync,
      reservationBytes: dataset.reservationBytes,
      dedup: dataset.dedup,
    };
    const raw = await this.client.post<any>(`${parentPoolName}/datasets`, payload, {
      zfsDatasetId: datasetId,
    });
    return mapZfsDataset(raw);
  }

  async updateDataset(
    name: string,
    dataset: Partial<ZfsDataset>,
    updateMask: string[]
  ): Promise<ZfsDataset> {
    const payload = {
      name,
      mountpoint: dataset.mountpoint,
      quotaBytes: dataset.quotaBytes,
      compression: dataset.compression,
      readonly: dataset.readonly,
      atime: dataset.atime,
      recordsize: dataset.recordsize,
      sync: dataset.sync,
      reservationBytes: dataset.reservationBytes,
      dedup: dataset.dedup,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask);
    return mapZfsDataset(raw);
  }

  async deleteDataset(name: string, recursive = false): Promise<void> {
    await this.client.delete(name, { recursive });
  }

  async snapshotDataset(name: string, snapshotName: string): Promise<ZfsDataset> {
    const raw = await this.client.customMethod<any>(name, 'snapshot', {
      snapshotName,
    });
    return mapZfsDataset(raw);
  }

  // Volumes (ZVols)
  async listVolumes(parentPoolName: string): Promise<ZfsVolume[]> {
    const res = await this.client.get<any>(`${parentPoolName}/volumes`);
    const items = res.zfsVolumes ?? res.zfs_volumes ?? [];
    return items.map(mapZfsVolume);
  }

  async getVolume(name: string): Promise<ZfsVolume> {
    const raw = await this.client.get<any>(name);
    return mapZfsVolume(raw);
  }

  async createVolume(
    parentPoolName: string,
    volumeId: string,
    volume: Partial<ZfsVolume>
  ): Promise<ZfsVolume> {
    const payload = {
      sizeBytes: volume.sizeBytes,
      volblocksize: volume.volblocksize,
      compression: volume.compression,
      thinProvisioned: volume.thinProvisioned,
      sync: volume.sync,
      readonly: volume.readonly,
      dedup: volume.dedup,
    };
    const raw = await this.client.post<any>(`${parentPoolName}/volumes`, payload, {
      zfsVolumeId: volumeId,
    });
    return mapZfsVolume(raw);
  }

  async updateVolume(
    name: string,
    volume: Partial<ZfsVolume>,
    updateMask: string[]
  ): Promise<ZfsVolume> {
    const payload = {
      name,
      sizeBytes: volume.sizeBytes,
      compression: volume.compression,
      thinProvisioned: volume.thinProvisioned,
      sync: volume.sync,
      readonly: volume.readonly,
      dedup: volume.dedup,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask);
    return mapZfsVolume(raw);
  }

  async deleteVolume(name: string): Promise<void> {
    await this.client.delete(name);
  }
}

// ---------------------------------------------------------------------------
// 4. HttpKvmAdapter
// ---------------------------------------------------------------------------

export class HttpKvmAdapter implements KvmPort {
  constructor(private readonly client: AipClient) {}

  async listVirtualMachines(): Promise<VirtualMachine[]> {
    const res = await this.client.get<any>('virtualMachines');
    const items = res.virtualMachines ?? res.virtual_machines ?? [];
    return items.map(mapVirtualMachine);
  }

  async getVirtualMachine(name: string): Promise<VirtualMachine> {
    const raw = await this.client.get<any>(name);
    return mapVirtualMachine(raw);
  }

  async createVirtualMachine(
    vmId: string,
    vm: Partial<VirtualMachine>
  ): Promise<VirtualMachine> {
    const payload = {
      vcpus: vm.vcpus,
      memoryMib: vm.memoryMib,
      diskPath: vm.diskPath,
      diskSizeGib: vm.diskSizeGib,
      isoImage: vm.isoImage,
      cdromIsoImage: vm.cdromIsoImage,
      cdroms: vm.cdroms,
      networkBridge: vm.networkBridge,
      autostart: vm.autostart,
      osVariant: vm.osVariant,
      description: vm.description,
      sockets: vm.sockets,
      cores: vm.cores,
      cpuType: vm.cpuType,
      cpuUnits: vm.cpuUnits,
      cpuLimit: vm.cpuLimit,
      numa: vm.numa,
      balloonMinMib: vm.balloonMinMib,
      hugepages: vm.hugepages,
      machineType: vm.machineType,
      biosType: vm.biosType,
      tpmVersion: vm.tpmVersion,
      secureBoot: vm.secureBoot,
      disks: vm.disks,
      networkInterfaces: vm.networkInterfaces,
      cloudInit: vm.cloudInit,
      bootOrder: vm.bootOrder,
      watchdogModel: vm.watchdogModel,
      watchdogAction: vm.watchdogAction,
      displayType: vm.displayType,
      qemuCommandlineArgs: vm.qemuCommandlineArgs,
    };
    const raw = await this.client.post<any>('virtualMachines', payload, {
      virtualMachineId: vmId,
    });
    return mapVirtualMachine(raw);
  }

  async updateVirtualMachine(
    name: string,
    vm: Partial<VirtualMachine>,
    updateMask: string[]
  ): Promise<VirtualMachine> {
    const payload = {
      name,
      vcpus: vm.vcpus,
      memoryMib: vm.memoryMib,
      autostart: vm.autostart,
      description: vm.description,
      isoImage: vm.isoImage,
      cdromIsoImage: vm.cdromIsoImage,
      cdroms: vm.cdroms,
      sockets: vm.sockets,
      cores: vm.cores,
      cpuType: vm.cpuType,
      numa: vm.numa,
      balloonMinMib: vm.balloonMinMib,
      hugepages: vm.hugepages,
      machineType: vm.machineType,
      biosType: vm.biosType,
      tpmVersion: vm.tpmVersion,
      secureBoot: vm.secureBoot,
      disks: vm.disks,
      networkInterfaces: vm.networkInterfaces,
      cloudInit: vm.cloudInit,
      bootOrder: vm.bootOrder,
      watchdogModel: vm.watchdogModel,
      watchdogAction: vm.watchdogAction,
      displayType: vm.displayType,
      qemuCommandlineArgs: vm.qemuCommandlineArgs,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask);
    return mapVirtualMachine(raw);
  }

  async deleteVirtualMachine(name: string): Promise<void> {
    await this.client.delete(name);
  }

  async startVirtualMachine(name: string): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'start', {});
    return mapVirtualMachine(raw);
  }

  async stopVirtualMachine(name: string, force = false): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'stop', { force });
    return mapVirtualMachine(raw);
  }

  async rebootVirtualMachine(name: string, force = false): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'reboot', { force });
    return mapVirtualMachine(raw);
  }

  async resetVirtualMachine(name: string): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'reset', {});
    return mapVirtualMachine(raw);
  }

  async pauseVirtualMachine(name: string): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'pause', {});
    return mapVirtualMachine(raw);
  }

  async resumeVirtualMachine(name: string): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'resume', {});
    return mapVirtualMachine(raw);
  }

  async cloneVirtualMachine(
    name: string,
    newId: string,
    newName?: string,
    targetPool?: string,
    linkedClone = true
  ): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'clone', {
      newVirtualMachineId: newId,
      newName: newName || newId,
      targetPool: targetPool || 'tank',
      linkedClone,
    });
    return mapVirtualMachine(raw);
  }

  async attachMedia(name: string, isoPath: string, deviceId = ''): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'attachMedia', {
      deviceId,
      isoPath,
    });
    return mapVirtualMachine(raw);
  }

  async ejectMedia(name: string, deviceId = ''): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(name, 'ejectMedia', {
      deviceId,
    });
    return mapVirtualMachine(raw);
  }

  async listSnapshots(vmName: string): Promise<VirtualMachineSnapshot[]> {
    const res = await this.client.get<any>(`${vmName}/snapshots`);
    const items = res.snapshots ?? [];
    return items.map(mapVirtualMachineSnapshot);
  }

  async createSnapshot(
    vmName: string,
    snapshotId: string,
    description = '',
    includeRam = false
  ): Promise<VirtualMachineSnapshot> {
    const raw = await this.client.post<any>(`${vmName}/snapshots`, {
      snapshot: {
        description,
        includeRam,
      },
    }, {
      snapshotId,
    });
    return mapVirtualMachineSnapshot(raw);
  }

  async rollbackSnapshot(snapName: string): Promise<VirtualMachine> {
    const raw = await this.client.customMethod<any>(snapName, 'rollback', {});
    return mapVirtualMachine(raw);
  }

  async deleteSnapshot(snapName: string): Promise<void> {
    await this.client.delete(snapName);
  }

  async openVirtualMachineConsole(name: string): Promise<VirtualMachineConsoleSession> {
    const raw = await this.client.customMethod<any>(name, 'openConsole', {});
    return {
      vmName: raw.vmName ?? raw.vm_name ?? '',
      token: raw.token ?? '',
      websocketUrl: raw.websocketUrl ?? raw.websocket_url ?? '',
      vncPort: Number(raw.vncPort ?? raw.vnc_port ?? 5900),
      resolution: raw.resolution ?? '1024x768',
      expiresAt: raw.expiresAt ?? raw.expires_at ?? '',
    };
  }

  async listIsos(): Promise<StorageImage[]> {
    const res = await this.client.get<any>('storage/isos');
    const items = res?.isos || [];
    return items.map((raw: any) => ({
      name: raw.name ?? '',
      path: raw.path ?? '',
      sizeBytes: Number(raw.sizeBytes ?? raw.size_bytes ?? 0),
      sizeFormatted: raw.sizeFormatted ?? raw.size_formatted ?? '',
      modTime: raw.modTime ?? raw.mod_time ?? '',
    }));
  }

  async uploadIso(file: File, onProgress?: UploadProgressCallback): Promise<StorageImage> {
    const fd = new FormData();
    fd.append('file', file, file.name);
    const res = await this.client.postMultipart<any>('storage/isos/upload', fd, onProgress);
    const raw = res?.iso ?? res ?? {};
    return {
      name: raw.name ?? '',
      path: raw.path ?? '',
      sizeBytes: Number(raw.sizeBytes ?? raw.size_bytes ?? 0),
      sizeFormatted: raw.sizeFormatted ?? raw.size_formatted ?? '',
      modTime: raw.modTime ?? raw.mod_time ?? '',
    };
  }

  async deleteIso(filename: string): Promise<void> {
    await this.client.delete('storage/isos', { filename });
  }
}

// ---------------------------------------------------------------------------
// 5. HttpDockerAdapter
// ---------------------------------------------------------------------------

export class HttpDockerAdapter implements DockerPort {
  constructor(private readonly client: AipClient) {}

  async listContainers(): Promise<DockerContainer[]> {
    const res = await this.client.get<any>('dockerContainers');
    const items = res.dockerContainers ?? res.docker_containers ?? [];
    return items.map(mapDockerContainer);
  }

  async getContainer(name: string): Promise<DockerContainer> {
    const raw = await this.client.get<any>(name);
    return mapDockerContainer(raw);
  }

  async createContainer(
    containerId: string,
    container: Partial<DockerContainer>
  ): Promise<DockerContainer> {
    const payload = {
      image: container.image,
      ports: container.ports ?? [],
      volumes: container.volumes ?? [],
      environment: container.environment ?? [],
      restartPolicy: container.restartPolicy,
      networkMode: container.networkMode,
      memoryLimitMib: container.memoryLimitMib,
      command: container.command ?? [],
      privileged: container.privileged ?? false,
      composeYaml: container.composeYaml,
    };
    const raw = await this.client.post<any>('dockerContainers', payload, {
      dockerContainerId: containerId,
    });
    return mapDockerContainer(raw);
  }

  async updateContainer(
    name: string,
    container: Partial<DockerContainer>,
    updateMask?: string[]
  ): Promise<DockerContainer> {
    const payload = {
      name,
      image: container.image,
      ports: container.ports,
      volumes: container.volumes,
      environment: container.environment,
      restartPolicy: container.restartPolicy,
      networkMode: container.networkMode,
      memoryLimitMib: container.memoryLimitMib,
      command: container.command,
      privileged: container.privileged,
      composeYaml: container.composeYaml,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask ?? []);
    return mapDockerContainer(raw);
  }

  async getContainerLogs(name: string, tail = 100): Promise<string> {
    const res = await this.client.get<any>(`${name}:logs`, { tail });
    return res.logs ?? '';
  }

  async deleteContainer(name: string, force = true): Promise<void> {
    await this.client.delete(name, { force });
  }

  async startContainer(name: string): Promise<DockerContainer> {
    const raw = await this.client.customMethod<any>(name, 'start', {});
    return mapDockerContainer(raw);
  }

  async stopContainer(name: string): Promise<DockerContainer> {
    const raw = await this.client.customMethod<any>(name, 'stop', {});
    return mapDockerContainer(raw);
  }

  async restartContainer(name: string): Promise<DockerContainer> {
    const raw = await this.client.customMethod<any>(name, 'restart', {});
    return mapDockerContainer(raw);
  }
}

// ---------------------------------------------------------------------------
// 5.1 HttpDockerAppAdapter (TrueNAS SCALE Compose Descriptors)
// ---------------------------------------------------------------------------

export class HttpDockerAppAdapter implements DockerAppPort {
  constructor(private readonly client: AipClient) {}

  async listApps(): Promise<DockerApp[]> {
    const res = await this.client.get<{ dockerApps?: any[]; docker_apps?: any[] }>('dockerApps');
    const items = res.dockerApps ?? res.docker_apps ?? [];
    return items.map(mapDockerApp);
  }

  async getApp(name: string): Promise<DockerApp> {
    const raw = await this.client.get<any>(name);
    return mapDockerApp(raw);
  }

  async createApp(appId: string, composeYaml: string, title?: string): Promise<DockerApp> {
    const payload = {
      name: `dockerApps/${appId}`,
      id: appId,
      title: title || appId,
      composeYaml,
    };
    const raw = await this.client.post<any>('dockerApps', payload, {
      dockerAppId: appId,
    });
    return mapDockerApp(raw);
  }

  async updateApp(name: string, composeYaml: string, title?: string): Promise<DockerApp> {
    const payload = {
      name,
      title,
      composeYaml,
    };
    const raw = await this.client.patch<any>(name, payload, ['compose_yaml', 'title']);
    return mapDockerApp(raw);
  }

  async deleteApp(name: string, deleteVolumes = false): Promise<void> {
    await this.client.delete(name, { deleteVolumes });
  }

  async startApp(name: string): Promise<DockerApp> {
    const raw = await this.client.customMethod<any>(name, 'start', {});
    return mapDockerApp(raw);
  }

  async stopApp(name: string): Promise<DockerApp> {
    const raw = await this.client.customMethod<any>(name, 'stop', {});
    return mapDockerApp(raw);
  }

  async restartApp(name: string): Promise<DockerApp> {
    const raw = await this.client.customMethod<any>(name, 'restart', {});
    return mapDockerApp(raw);
  }

  async upgradeApp(
    name: string,
    takeSnapshot = true,
    onProgress?: DockerAppUpgradeProgressCallback
  ): Promise<DockerApp> {
    let finalApp: DockerApp | null = null;
    let streamError: string | null = null;
    let sawDone = false;

    await this.client.streamCustomMethod<any>(
      name,
      'upgradeStream',
      { take_snapshot: takeSnapshot },
      (raw) => {
        const mappedApp = raw.app ? mapDockerApp(raw.app) : undefined;
        if (mappedApp) {
          finalApp = mappedApp;
        }
        const errText = raw.error ? String(raw.error) : undefined;
        if (errText) {
          streamError = errText;
        }
        const done = Boolean(raw.done);
        if (done) {
          sawDone = true;
        }
        const progress: DockerAppUpgradeProgress = {
          stage: String(raw.stage ?? ''),
          message: String(raw.message ?? ''),
          percent: Number(raw.percent ?? 0),
          currentBytes: normalizeInt64(raw.currentBytes ?? raw.current_bytes),
          totalBytes: normalizeInt64(raw.totalBytes ?? raw.total_bytes),
          currentImage: String(raw.currentImage ?? raw.current_image ?? ''),
          completedImages: Number(raw.completedImages ?? raw.completed_images ?? 0),
          totalImages: Number(raw.totalImages ?? raw.total_images ?? 0),
          done,
          error: errText,
          app: mappedApp,
        };
        onProgress?.(progress);
      }
    );

    if (streamError) {
      throw new Error(streamError);
    }
    if (!sawDone) {
      throw new Error('Upgrade stream ended unexpectedly before completion');
    }
    if (finalApp) {
      return finalApp;
    }
    return this.getApp(name);
  }

  async getAppLogs(name: string, tail = 100, serviceName?: string): Promise<{ logs: string; lineCount: number }> {
    const params: Record<string, any> = { tail };
    if (serviceName) {
      // grpc-gateway accepts either JSON (camelCase) or proto (snake_case) names, but rejects a
      // request that sets the same field under both ("duplicate field").
      params.serviceName = serviceName;
    }
    const res = await this.client.get<any>(`${name}:logs`, params);
    return {
      logs: res.logs ?? '',
      lineCount: res.lineCount ?? res.line_count ?? 0,
    };
  }

  async getDockerConfig(): Promise<DockerConfig> {
    const raw = await this.client.get<any>('dockerConfig');
    const dataset = raw?.dataset || (raw?.pool ? `${raw.pool}/apps` : 'tank/apps');
    const pool = raw?.pool || (dataset.includes('/') ? dataset.split('/')[0] : 'tank');
    const mountpoint = raw?.mountpoint ?? `/${dataset}`;
    const appdataPath = raw?.appdataPath ?? raw?.appdata_path ?? raw?.appdataDataset ?? `${mountpoint}/appdata`;
    const dockerDataRoot = raw?.dockerDataRoot ?? raw?.docker_data_root ?? `${mountpoint}/docker`;
    const isSelected = Boolean(raw?.datasetSelected ?? raw?.dataset_selected ?? raw?.poolSelected ?? raw?.pool_selected ?? false);
    return {
      dataset,
      pool,
      mountpoint,
      appdataPath,
      dockerDataRoot,
      availableDatasets: raw?.availableDatasets ?? raw?.available_datasets ?? [dataset],
      availablePools: raw?.availablePools ?? raw?.available_pools ?? [pool],
      datasetSelected: isSelected,
      appdataDataset: appdataPath,
      poolSelected: isSelected,
    };
  }

  async updateDockerConfig(dataset: string, pool?: string): Promise<DockerConfig> {
    const targetPool = pool || (dataset.includes('/') ? dataset.split('/')[0] : 'tank');
    const raw = await this.client.patch<any>('dockerConfig', {
      dockerConfig: { dataset, pool: targetPool },
    });
    const resDataset = raw?.dataset || dataset;
    const resPool = raw?.pool || targetPool;
    const mountpoint = raw?.mountpoint ?? `/${resDataset}`;
    const appdataPath = raw?.appdataPath ?? raw?.appdata_path ?? `${mountpoint}/appdata`;
    const dockerDataRoot = raw?.dockerDataRoot ?? raw?.docker_data_root ?? `${mountpoint}/docker`;
    return {
      dataset: resDataset,
      pool: resPool,
      mountpoint,
      appdataPath,
      dockerDataRoot,
      availableDatasets: raw?.availableDatasets ?? raw?.available_datasets ?? [resDataset],
      availablePools: raw?.availablePools ?? raw?.available_pools ?? [resPool],
      datasetSelected: Boolean(raw?.datasetSelected ?? raw?.dataset_selected ?? true),
      appdataDataset: appdataPath,
      poolSelected: Boolean(raw?.poolSelected ?? raw?.pool_selected ?? true),
    };
  }

  async listDirectories(path?: string): Promise<DirectoryList> {
    const params: Record<string, any> = {};
    if (path) params.path = path;
    const raw = await this.client.get<any>('filesystem:directories', params);
    const rawEntries = raw?.entries ?? [];
    return {
      currentPath: raw?.currentPath ?? raw?.current_path ?? (path || '/'),
      parentPath: raw?.parentPath ?? raw?.parent_path ?? '/',
      entries: rawEntries.map((e: any) => ({
        name: e.name ?? '',
        path: e.path ?? '',
        isDir: Boolean(e.isDir ?? e.is_dir ?? true),
      })),
    };
  }

  async checkHostPort(port: number, protocol = 'tcp', excludeAppId = ''): Promise<HostPortStatus> {
    const params: Record<string, any> = { port, protocol };
    if (excludeAppId) params.exclude_app_id = excludeAppId;
    const raw = await this.client.get<any>('docker/ports/check', params);
    return {
      port: Number(raw?.port ?? port),
      protocol: String(raw?.protocol ?? protocol),
      available: Boolean(raw?.available ?? false),
      inUseBy: String(raw?.inUseBy ?? raw?.in_use_by ?? ''),
    };
  }

  async listRegistries(): Promise<DockerRegistry[]> {
    const raw = await this.client.get<any>('dockerRegistries');
    return (raw?.dockerRegistries ?? raw?.docker_registries ?? []).map(mapDockerRegistry);
  }

  async createRegistry(input: DockerRegistryInput): Promise<DockerRegistry> {
    const raw = await this.client.post<any>('dockerRegistries', {
      server: input.server,
      username: input.username,
      password: input.password ?? '',
      description: input.description ?? '',
    });
    return mapDockerRegistry(raw);
  }

  async updateRegistry(name: string, input: DockerRegistryInput): Promise<DockerRegistry> {
    const paths = ['server', 'username', 'description'];
    const body: Record<string, any> = {
      server: input.server,
      username: input.username,
      description: input.description ?? '',
    };
    if (input.password) {
      body.password = input.password;
      paths.push('password');
    }
    const raw = await this.client.patch<any>(name, body, paths);
    return mapDockerRegistry(raw);
  }

  async deleteRegistry(name: string): Promise<void> {
    await this.client.delete(name);
  }

  async checkHostPorts(ports: number[], protocol = 'tcp', excludeAppId = ''): Promise<HostPortStatus[]> {
    if (!ports || ports.length === 0) return [];
    const body: Record<string, any> = {
      ports,
      protocol,
    };
    if (excludeAppId) body.exclude_app_id = excludeAppId;
    const raw = await this.client.post<any>('docker/ports/check', body);
    const rawPorts = raw?.ports ?? [];
    return rawPorts.map((p: any) => ({
      port: Number(p.port),
      protocol: String(p.protocol || protocol),
      available: Boolean(p.available),
      inUseBy: String(p.inUseBy ?? p.in_use_by ?? ''),
    }));
  }

  async listNetworks(): Promise<DockerNetworkInfo[]> {
    try {
      const raw = await this.client.get<any>('dockerNetworks');
      const items = raw?.networks ?? [];
      return items.map((n: any) => ({
        id: String(n.id || n.name || ''),
        name: String(n.name || ''),
        driver: String(n.driver || 'bridge'),
        scope: String(n.scope || 'local'),
        internal: Boolean(n.internal ?? false),
        attachable: Boolean(n.attachable ?? false),
        ipamSubnets: Array.isArray(n.ipamSubnets ?? n.ipam_subnets)
          ? (n.ipamSubnets ?? n.ipam_subnets).map(String)
          : [],
      }));
    } catch {
      return [
        { id: 'bridge', name: 'bridge', driver: 'bridge', scope: 'local' },
        { id: 'host', name: 'host', driver: 'host', scope: 'local' },
        { id: 'none', name: 'none', driver: 'null', scope: 'local' },
      ];
    }
  }
}

// ---------------------------------------------------------------------------
// 6. HttpLxcAdapter
// ---------------------------------------------------------------------------

export class HttpLxcAdapter implements LxcPort {
  constructor(private readonly client: AipClient) {}

  async listContainers(): Promise<LxcContainer[]> {
    const res = await this.client.get<any>('lxcContainers');
    const items = res.lxcContainers ?? res.lxc_containers ?? [];
    return items.map(mapLxcContainer);
  }

  async getContainer(name: string): Promise<LxcContainer> {
    const raw = await this.client.get<any>(name);
    return mapLxcContainer(raw);
  }

  async createContainer(
    containerId: string,
    container: Partial<LxcContainer>
  ): Promise<LxcContainer> {
    const payload = {
      containerName: container.containerName,
      distribution: container.distribution,
      release: container.release,
      architecture: container.architecture,
      autostart: container.autostart,
      unprivileged: container.unprivileged,
      rootfsPath: container.rootfsPath,
      memoryLimitMib: container.memoryLimitMib,
      cpuCores: container.cpuCores,
      templateArchive: container.templateArchive,
      mountPoints: container.mountPoints?.map(mp => ({
        hostPath: mp.hostPath,
        containerPath: mp.containerPath,
        readOnly: Boolean(mp.readOnly),
      })),
      gpuEnabled: Boolean(container.gpuEnabled),
      description: container.description,
      networkBridge: container.networkBridge,
      installRecipe: container.installRecipe,
      installScriptUrl: container.installScriptUrl,
      templateDownloadUrl: container.templateDownloadUrl,
    };
    const raw = await this.client.post<any>('lxcContainers', payload, {
      lxcContainerId: containerId,
    });
    return mapLxcContainer(raw);
  }

  async updateContainer(
    name: string,
    container: Partial<LxcContainer>,
    updateMask?: string[]
  ): Promise<LxcContainer> {
    const payload: any = {
      name,
      containerName: container.containerName,
      autostart: container.autostart,
      unprivileged: container.unprivileged,
      rootfsPath: container.rootfsPath,
      memoryLimitMib: container.memoryLimitMib,
      cpuCores: container.cpuCores,
      mountPoints: container.mountPoints?.map(mp => ({
        hostPath: mp.hostPath,
        containerPath: mp.containerPath,
        readOnly: Boolean(mp.readOnly),
      })),
      gpuEnabled: Boolean(container.gpuEnabled),
      description: container.description,
      networkBridge: container.networkBridge,
      installRecipe: container.installRecipe,
      installScriptUrl: container.installScriptUrl,
      templateDownloadUrl: container.templateDownloadUrl,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask ?? []);
    return mapLxcContainer(raw);
  }

  async deleteContainer(name: string, force = true): Promise<void> {
    await this.client.delete(name, { force });
  }

  async startContainer(name: string): Promise<LxcContainer> {
    const raw = await this.client.customMethod<any>(name, 'start', {});
    return mapLxcContainer(raw);
  }

  async stopContainer(name: string): Promise<LxcContainer> {
    const raw = await this.client.customMethod<any>(name, 'stop', {});
    return mapLxcContainer(raw);
  }

  async restartContainer(name: string): Promise<LxcContainer> {
    const raw = await this.client.customMethod<any>(name, 'restart', {});
    return mapLxcContainer(raw);
  }

  async freezeContainer(name: string): Promise<LxcContainer> {
    const raw = await this.client.customMethod<any>(name, 'freeze', {});
    return mapLxcContainer(raw);
  }

  async getContainerLogs(name: string, tail = 100): Promise<string> {
    const res = await this.client.get<any>(`${name}:logs`, { tail });
    return res?.logs ?? '';
  }

  async listTemplates(): Promise<StorageImage[]> {
    const res = await this.client.get<any>('storage/lxc-templates');
    const items = res?.templates || [];
    return items.map((raw: any) => ({
      name: raw.name ?? '',
      path: raw.path ?? '',
      sizeBytes: Number(raw.sizeBytes ?? raw.size_bytes ?? 0),
      sizeFormatted: raw.sizeFormatted ?? raw.size_formatted ?? '',
      modTime: raw.modTime ?? raw.mod_time ?? '',
    }));
  }

  async uploadTemplate(file: File, onProgress?: UploadProgressCallback): Promise<StorageImage> {
    const fd = new FormData();
    fd.append('file', file, file.name);
    const res = await this.client.postMultipart<any>('storage/lxc-templates/upload', fd, onProgress);
    const raw = res?.template ?? res ?? {};
    return {
      name: raw.name ?? '',
      path: raw.path ?? '',
      sizeBytes: Number(raw.sizeBytes ?? raw.size_bytes ?? 0),
      sizeFormatted: raw.sizeFormatted ?? raw.size_formatted ?? '',
      modTime: raw.modTime ?? raw.mod_time ?? '',
    };
  }

  async deleteTemplate(filename: string): Promise<void> {
    await this.client.delete('storage/lxc-templates', { filename });
  }

  async listCatalogItems(source?: string, category?: string, query?: string): Promise<{ items: LxcCatalogItem[]; totalSize: number; lastSyncTime: string }> {
    const params: Record<string, any> = {};
    if (source && source !== 'all') params.source = source;
    if (category && category !== 'all') params.category = category;
    if (query) params.query = query;

    const res = await this.client.get<any>('lxcCatalog/items', params);
    const rawItems = res?.items ?? [];
    return {
      items: rawItems.map(mapLxcCatalogItem),
      totalSize: Number(res?.totalSize ?? res?.total_size ?? rawItems.length),
      lastSyncTime: res?.lastSyncTime ?? res?.last_sync_time ?? '',
    };
  }

  async getCatalogItem(id: string): Promise<LxcCatalogItem> {
    const raw = await this.client.get<any>(`lxcCatalog/items/${encodeURIComponent(id)}`);
    return mapLxcCatalogItem(raw);
  }

  async syncCatalog(force = false): Promise<{ success: boolean; message: string; totalItems: number; lastSyncTime: string }> {
    const res = await this.client.customMethod<any>('lxcCatalog', 'sync', { force });
    return {
      success: Boolean(res?.success ?? true),
      message: res?.message ?? 'Sync completed',
      totalItems: Number(res?.totalItems ?? res?.total_items ?? 0),
      lastSyncTime: res?.lastSyncTime ?? res?.last_sync_time ?? '',
    };
  }
}

// ---------------------------------------------------------------------------
// 7. HttpShareAdapter
// ---------------------------------------------------------------------------

export class HttpShareAdapter implements SharePort {
  constructor(private readonly client: AipClient) {}

  // CIFS
  async listCifsShares(): Promise<CifsShare[]> {
    const res = await this.client.get<any>('cifsShares');
    const items = res.cifsShares ?? res.cifs_shares ?? [];
    return items.map(mapCifsShare);
  }

  async getCifsShare(name: string): Promise<CifsShare> {
    const raw = await this.client.get<any>(name);
    return mapCifsShare(raw);
  }

  async createCifsShare(shareId: string, share: Partial<CifsShare>): Promise<CifsShare> {
    const payload = {
      path: share.path,
      comment: share.comment,
      readOnly: share.readOnly,
      guestOk: share.guestOk,
      browseable: share.browseable,
      validUsers: share.validUsers ?? [],
      validGroups: share.validGroups ?? [],
      readList: share.readList ?? [],
      writeList: share.writeList ?? [],
      forceUser: share.forceUser,
      forceGroup: share.forceGroup,
      guestAccount: share.guestAccount,
      guestOnly: share.guestOnly,
      createMask: share.createMask,
      directoryMask: share.directoryMask,
      forceCreateMode: share.forceCreateMode,
      forceDirectoryMode: share.forceDirectoryMode,
      shadowCopy: share.shadowCopy,
      recycleBin: share.recycleBin,
      enabled: share.enabled,
    };
    const raw = await this.client.post<any>('cifsShares', payload, {
      cifsShareId: shareId,
    });
    return mapCifsShare(raw);
  }

  async updateCifsShare(
    name: string,
    share: Partial<CifsShare>,
    updateMask: string[]
  ): Promise<CifsShare> {
    const payload = {
      name,
      path: share.path,
      comment: share.comment,
      readOnly: share.readOnly,
      guestOk: share.guestOk,
      browseable: share.browseable,
      validUsers: share.validUsers,
      validGroups: share.validGroups,
      readList: share.readList,
      writeList: share.writeList,
      forceUser: share.forceUser,
      forceGroup: share.forceGroup,
      guestAccount: share.guestAccount,
      guestOnly: share.guestOnly,
      createMask: share.createMask,
      directoryMask: share.directoryMask,
      forceCreateMode: share.forceCreateMode,
      forceDirectoryMode: share.forceDirectoryMode,
      shadowCopy: share.shadowCopy,
      recycleBin: share.recycleBin,
      enabled: share.enabled,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask);
    return mapCifsShare(raw);
  }

  async deleteCifsShare(name: string): Promise<void> {
    await this.client.delete(name);
  }

  async getCifsGlobalConfig(): Promise<CifsGlobalConfig> {
    const raw = await this.client.get<any>('cifsGlobalConfig');
    return mapCifsGlobalConfig(raw);
  }

  async updateCifsGlobalConfig(
    config: Partial<CifsGlobalConfig>,
    updateMask?: string[]
  ): Promise<CifsGlobalConfig> {
    const payload = {
      name: 'cifsGlobalConfig',
      workgroup: config.workgroup,
      serverString: config.serverString,
      security: config.security,
      mapToGuest: config.mapToGuest,
      guestAccount: config.guestAccount,
      maxLogSize: config.maxLogSize,
      disableSpoolss: config.disableSpoolss,
      fruitAapl: config.fruitAapl,
      wsddEnabled: config.wsddEnabled,
    };
    const raw = await this.client.patch<any>('cifsGlobalConfig', payload, updateMask);
    return mapCifsGlobalConfig(raw);
  }

  // WebDAV
  async listWebdavShares(): Promise<WebdavShare[]> {
    const res = await this.client.get<any>('webdavShares');
    const items = res.webdavShares ?? res.webdav_shares ?? [];
    return items.map(mapWebdavShare);
  }

  async getWebdavShare(name: string): Promise<WebdavShare> {
    const raw = await this.client.get<any>(name);
    return mapWebdavShare(raw);
  }

  async createWebdavShare(
    shareId: string,
    share: Partial<WebdavShare>
  ): Promise<WebdavShare> {
    const payload = {
      path: share.path,
      description: share.description,
      readOnly: share.readOnly,
      allowedUsers: share.allowedUsers ?? [],
      allowedGroups: share.allowedGroups ?? [],
      enabled: share.enabled,
    };
    const raw = await this.client.post<any>('webdavShares', payload, {
      webdavShareId: shareId,
    });
    return mapWebdavShare(raw);
  }

  async updateWebdavShare(
    name: string,
    share: Partial<WebdavShare>,
    updateMask: string[]
  ): Promise<WebdavShare> {
    const payload = {
      name,
      path: share.path,
      description: share.description,
      readOnly: share.readOnly,
      allowedUsers: share.allowedUsers,
      allowedGroups: share.allowedGroups,
      enabled: share.enabled,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask);
    return mapWebdavShare(raw);
  }

  async deleteWebdavShare(name: string): Promise<void> {
    await this.client.delete(name);
  }
}

// ---------------------------------------------------------------------------
// 8. HttpIdentityAdapter
// ---------------------------------------------------------------------------

export class HttpIdentityAdapter implements IdentityPort {
  constructor(private readonly client: AipClient) {}

  async listUsers(includeSystemAccounts = false): Promise<User[]> {
    const res = await this.client.get<any>('users', {
      includeSystemAccounts,
    });
    const items = res.users ?? [];
    return items.map(mapUser);
  }

  async getUser(name: string): Promise<User> {
    const raw = await this.client.get<any>(name);
    return mapUser(raw);
  }

  async createUser(userId: string, user: Partial<User>): Promise<User> {
    const payload = {
      uid: user.uid,
      primaryGid: user.primaryGid,
      primaryGroup: user.primaryGroup,
      supplementaryGroups: user.supplementaryGroups ?? [],
      fullName: user.fullName,
      homeDirectory: user.homeDirectory,
      shell: user.shell,
      sshEnabled: user.sshEnabled,
      sshPasswordAuth: user.sshPasswordAuth,
      sshAuthorizedKeys: user.sshAuthorizedKeys ?? [],
      locked: user.locked,
      password: user.password,
      isAdmin: user.isAdmin,
      smbEnabled: user.smbEnabled,
      smbPassword: user.smbPassword,
    };
    const raw = await this.client.post<any>('users', payload, {
      userId,
    });
    return mapUser(raw);
  }

  async updateUser(
    name: string,
    user: Partial<User>,
    updateMask: string[]
  ): Promise<User> {
    const payload = {
      name,
      primaryGroup: user.primaryGroup,
      supplementaryGroups: user.supplementaryGroups,
      fullName: user.fullName,
      homeDirectory: user.homeDirectory,
      shell: user.shell,
      sshEnabled: user.sshEnabled,
      sshPasswordAuth: user.sshPasswordAuth,
      sshAuthorizedKeys: user.sshAuthorizedKeys,
      locked: user.locked,
      password: user.password,
      isAdmin: user.isAdmin,
      smbEnabled: user.smbEnabled,
      smbPassword: user.smbPassword,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask);
    return mapUser(raw);
  }

  async deleteUser(name: string, removeHome = false): Promise<void> {
    await this.client.delete(name, {
      removeHome,
    });
  }

  async listGroups(includeSystemGroups = false): Promise<Group[]> {
    const res = await this.client.get<any>('groups', {
      includeSystemGroups,
    });
    const items = res.groups ?? [];
    return items.map(mapGroup);
  }

  async getGroup(name: string): Promise<Group> {
    const raw = await this.client.get<any>(name);
    return mapGroup(raw);
  }

  async createGroup(groupId: string, group: Partial<Group>): Promise<Group> {
    const payload = {
      gid: group.gid,
      members: group.members ?? [],
    };
    const raw = await this.client.post<any>('groups', payload, {
      groupId,
    });
    return mapGroup(raw);
  }

  async updateGroup(
    name: string,
    group: Partial<Group>,
    updateMask: string[]
  ): Promise<Group> {
    const payload = {
      name,
      gid: group.gid,
      members: group.members,
    };
    const raw = await this.client.patch<any>(name, payload, updateMask);
    return mapGroup(raw);
  }

  async deleteGroup(name: string): Promise<void> {
    await this.client.delete(name);
  }
}

// ---------------------------------------------------------------------------
// 9. HttpCatalogAdapter (TrueNAS SCALE App Catalog)
// ---------------------------------------------------------------------------

function mapCatalogQuestion(raw: any): CatalogQuestion {
  return {
    variable: raw?.variable ?? '',
    label: raw?.label ?? '',
    description: raw?.description ?? '',
    type: raw?.type ?? 'string',
    defaultValue: raw?.defaultValue ?? raw?.default_value ?? '',
    required: Boolean(raw?.required ?? false),
    group: raw?.group ?? '',
    options: raw?.options ?? [],
    mountPath: raw?.mountPath ?? raw?.mount_path ?? '',
  };
}

function mapCatalogQuestionGroup(raw: any): CatalogQuestionGroup {
  return {
    name: raw?.name ?? '',
    description: raw?.description ?? '',
    questions: (raw?.questions ?? []).map(mapCatalogQuestion),
  };
}

function mapCatalogApp(raw: any): CatalogApp {
  const rawGroups = raw?.questionGroups ?? raw?.question_groups ?? [];
  const rawQuestions = raw?.questions ?? [];
  return {
    appId: raw?.appId ?? raw?.app_id ?? '',
    title: raw?.title ?? '',
    description: raw?.description ?? '',
    category: raw?.category ?? '',
    categories: raw?.categories ?? [],
    iconUrl: raw?.iconUrl ?? raw?.icon_url ?? '',
    home: raw?.home ?? '',
    train: raw?.train ?? 'community',
    version: raw?.version ?? '',
    appVersion: raw?.appVersion ?? raw?.app_version ?? '',
    tags: raw?.tags ?? [],
    screenshots: raw?.screenshots ?? [],
    sources: raw?.sources ?? [],
    containerImage: raw?.containerImage ?? raw?.container_image ?? '',
    composeYaml: raw?.composeYaml ?? raw?.compose_yaml ?? '',
    defaultPort: Number(raw?.defaultPort ?? raw?.default_port ?? 0),
    questionGroups: rawGroups.map(mapCatalogQuestionGroup),
    questions: rawQuestions.map(mapCatalogQuestion),
  };
}

export class HttpCatalogAdapter implements CatalogPort {
  constructor(private readonly client: AipClient) {}

  async listApps(train?: string, category?: string, query?: string): Promise<{ apps: CatalogApp[]; totalSize: number; lastSyncTime?: string }> {
    const params: Record<string, any> = {};
    if (train) params.train = train;
    if (category) params.category = category;
    if (query) params.query = query;

    const res = await this.client.get<any>('catalog/apps', params);
    const items = res?.apps ?? [];
    return {
      apps: items.map(mapCatalogApp),
      totalSize: Number(res?.totalSize ?? res?.total_size ?? items.length),
      lastSyncTime: res?.lastSyncTime ?? res?.last_sync_time ?? '',
    };
  }

  async getApp(appId: string, train?: string): Promise<CatalogApp> {
    const params: Record<string, any> = {};
    if (train) params.train = train;
    const raw = await this.client.get<any>(`catalog/apps/${appId}`, params);
    return mapCatalogApp(raw);
  }

  async syncCatalog(force = true): Promise<{ success: boolean; message: string; totalApps: number; lastSyncTime: string }> {
    const raw = await this.client.customMethod<any>('catalog', 'sync', { force });
    return {
      success: Boolean(raw?.success ?? true),
      message: String(raw?.message ?? ''),
      totalApps: Number(raw?.totalApps ?? raw?.total_apps ?? 0),
      lastSyncTime: String(raw?.lastSyncTime ?? raw?.last_sync_time ?? ''),
    };
  }
}

function mapDockerRegistry(raw: any): DockerRegistry {
  return {
    name: String(raw?.name ?? ''),
    server: String(raw?.server ?? ''),
    username: String(raw?.username ?? ''),
    hasPassword: Boolean(raw?.hasPassword ?? raw?.has_password ?? false),
    description: String(raw?.description ?? ''),
    lastLoginStatus: String(raw?.lastLoginStatus ?? raw?.last_login_status ?? ''),
    lastLoginTime: String(raw?.lastLoginTime ?? raw?.last_login_time ?? ''),
  };
}

export function mapCronJob(raw: any): CronJob {
  return {
    name: String(raw?.name ?? ''),
    id: String(raw?.id ?? raw?.name?.replace(/^cronJobs\//, '') ?? ''),
    title: String(raw?.title ?? ''),
    description: String(raw?.description ?? ''),
    schedule: String(raw?.schedule ?? ''),
    image: String(raw?.image ?? ''),
    command: Array.isArray(raw?.command) ? raw.command : [],
    args: Array.isArray(raw?.args) ? raw.args : [],
    env: (raw?.env ?? []).map((e: any) => ({ name: String(e?.name ?? ''), value: String(e?.value ?? '') })),
    volumes: (raw?.volumes ?? []).map((v: any) => ({
      hostPath: String(v?.hostPath ?? v?.host_path ?? ''),
      mountPath: String(v?.mountPath ?? v?.mount_path ?? ''),
      readOnly: Boolean(v?.readOnly ?? v?.read_only ?? false),
    })),
    enabled: Boolean(raw?.enabled ?? true),
    concurrencyPolicy: String(raw?.concurrencyPolicy ?? raw?.concurrency_policy ?? 'Forbid'),
    restartPolicy: String(raw?.restartPolicy ?? raw?.restart_policy ?? 'Never'),
    timeoutSeconds: Number(raw?.timeoutSeconds ?? raw?.timeout_seconds ?? 0),
    state: String(raw?.state ?? 'IDLE'),
    lastScheduleTime: raw?.lastScheduleTime ?? raw?.last_schedule_time,
    lastSuccessfulTime: raw?.lastSuccessfulTime ?? raw?.last_successful_time,
    nextScheduleTime: raw?.nextScheduleTime ?? raw?.next_schedule_time,
    lastRunDuration: String(raw?.lastRunDuration ?? raw?.last_run_duration ?? ''),
    lastRunStatus: String(raw?.lastRunStatus ?? raw?.last_run_status ?? ''),
    lastRunExitCode: Number(raw?.lastRunExitCode ?? raw?.last_run_exit_code ?? 0),
    lastRunError: String(raw?.lastRunError ?? raw?.last_run_error ?? ''),
    createTime: raw?.createTime ?? raw?.create_time,
    updateTime: raw?.updateTime ?? raw?.update_time,
  };
}

export class HttpCronJobAdapter {
  constructor(private readonly client: AipClient) {}

  async listCronJobs(): Promise<CronJob[]> {
    const res = await this.client.get<any>('cronJobs');
    const items = res.cronJobs ?? res.cron_jobs ?? [];
    return items.map(mapCronJob);
  }

  async getCronJob(nameOrId: string): Promise<CronJob> {
    const path = nameOrId.startsWith('cronJobs/') ? nameOrId : `cronJobs/${nameOrId}`;
    const raw = await this.client.get<any>(path);
    return mapCronJob(raw);
  }

  async createCronJob(jobId: string, job: Partial<CronJob>): Promise<CronJob> {
    const payload = {
      name: `cronJobs/${jobId}`,
      id: jobId,
      title: job.title || jobId,
      description: job.description ?? '',
      schedule: job.schedule ?? '',
      image: job.image ?? '',
      command: job.command ?? [],
      args: job.args ?? [],
      env: (job.env ?? []).map((e) => ({
        name: e.name,
        value: e.value,
      })),
      volumes: (job.volumes ?? []).map((v) => ({
        hostPath: v.hostPath,
        mountPath: v.mountPath,
        readOnly: Boolean(v.readOnly),
      })),
      enabled: job.enabled ?? true,
      concurrencyPolicy: job.concurrencyPolicy ?? 'Forbid',
      restartPolicy: job.restartPolicy ?? 'Never',
      timeoutSeconds: job.timeoutSeconds ?? 0,
    };
    const raw = await this.client.post<any>('cronJobs', payload, {
      cronJobId: jobId,
    });
    return mapCronJob(raw);
  }

  async updateCronJob(name: string, job: Partial<CronJob>, updateMask?: string[]): Promise<CronJob> {
    const path = name.startsWith('cronJobs/') ? name : `cronJobs/${name}`;
    const payload: any = {
      name: path,
      id: path.replace(/^cronJobs\//, ''),
      title: job.title,
      description: job.description,
      schedule: job.schedule,
      image: job.image,
      command: job.command,
      args: job.args,
      env: (job.env ?? []).map((e) => ({
        name: e.name,
        value: e.value,
      })),
      volumes: (job.volumes ?? []).map((v) => ({
        hostPath: v.hostPath,
        mountPath: v.mountPath,
        readOnly: Boolean(v.readOnly),
      })),
      enabled: job.enabled,
      concurrencyPolicy: job.concurrencyPolicy,
      restartPolicy: job.restartPolicy,
      timeoutSeconds: job.timeoutSeconds,
    };
    const raw = await this.client.patch<any>(path, payload, updateMask);
    return mapCronJob(raw);
  }

  async deleteCronJob(name: string): Promise<void> {
    const path = name.startsWith('cronJobs/') ? name : `cronJobs/${name}`;
    await this.client.delete(path);
  }

  async runCronJob(name: string): Promise<CronJobRun> {
    const path = name.startsWith('cronJobs/') ? name : `cronJobs/${name}`;
    const raw = await this.client.customMethod<any>(path, 'run', {});
    return {
      runId: String(raw?.runId ?? raw?.run_id ?? ''),
      jobName: String(raw?.jobName ?? raw?.job_name ?? path),
      startTime: String(raw?.startTime ?? raw?.start_time ?? ''),
      endTime: raw?.endTime ?? raw?.end_time,
      duration: String(raw?.duration ?? ''),
      status: String(raw?.status ?? ''),
      exitCode: Number(raw?.exitCode ?? raw?.exit_code ?? 0),
      error: String(raw?.error ?? ''),
      logSnippet: String(raw?.logSnippet ?? raw?.log_snippet ?? ''),
    };
  }

  async getCronJobLogs(name: string, runId?: string, lines?: number): Promise<{ logs: string; runId?: string; status?: string; exitCode?: number }> {
    const path = name.startsWith('cronJobs/') ? name : `cronJobs/${name}`;
    const params: Record<string, string> = {};
    if (runId) params.run_id = runId;
    if (lines) params.lines = String(lines);
    const raw = await this.client.get<any>(`${path}:logs`, params);
    return {
      logs: String(raw?.logs ?? ''),
      runId: raw?.runId ?? raw?.run_id,
      status: raw?.status,
      exitCode: raw?.exitCode != null ? Number(raw.exitCode) : undefined,
    };
  }
}
