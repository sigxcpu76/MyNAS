<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import {
  mdiAccountGroup,
  mdiArrowLeft,
  mdiCalendarClock,
  mdiCamera,
  mdiCheckDecagram,
  mdiCircle,
  mdiClose,
  mdiCogOutline,
  mdiConsole,
  mdiContentCopy,
  mdiCubeOutline,
  mdiDatabase,
  mdiDatabaseCheck,
  mdiDatabaseSync,
  mdiDocker,
  mdiExport,
  mdiFileDocumentOutline,
  mdiFolderNetwork,
  mdiFolderOutline,
  mdiHarddisk,
  mdiInformationOutline,
  mdiLayers,
  mdiMonitor,
  mdiOpenInNew,
  mdiPause,
  mdiPlay,
  mdiPower,
  mdiRefresh,
  mdiRestart,
  mdiServer,
  mdiSnowflake,
  mdiStop,
  mdiTrashCanOutline,
  mdiUpdate,
  mdiWeb,
} from '@mdi/js';
import MdiIcon from './MdiIcon.vue';
import { services } from '../../container';
import {
  nasState,
  type NavTab,
  notify,
  refreshAllData,
  runTrackedTask,
  selectResource,
} from '../store';
import { navigateTo } from '../router';
import { confirmDelete, confirmModal } from '../modal';
import { computeStorageBlastRadius } from '../utils/storageBlastRadius';
import { toZfsSafeSlug } from '../../domain/id';
import type { VirtualMachine, LxcContainer, ZfsPool, DockerApp } from '../../domain/models';
import { getDockerAppIcon, getLxcContainerIcon, getVmIcon } from '../utils/appIcons';
import { resolveWebUrl } from '../dashboard/webAppsHelper';

const failedVmIcons = ref<Record<string, boolean>>({});
const failedDockerIcons = ref<Record<string, boolean>>({});
const failedLxcIcons = ref<Record<string, boolean>>({});

const emit = defineEmits<{
  (e: 'open-host-terminal'): void;
  (e: 'open-system-details'): void;
  (e: 'open-prerequisites'): void;
  (e: 'open-vm-console', vm: VirtualMachine): void;
  (e: 'open-lxc-terminal', ct: LxcContainer): void;
}>();

const selectedId = computed(() => nasState.selectedResourceId || 'node:local');

// Target item resolution
const currentVm = computed<VirtualMachine | null>(() => {
  if (!selectedId.value.startsWith('vm:')) return null;
  const name = selectedId.value.replace('vm:', '');
  return (
    nasState.vms.find(
      (v) =>
        v.name === name ||
        v.name === `virtualMachines/${name}` ||
        v.vmName === name
    ) || null
  );
});

const currentLxc = computed<LxcContainer | null>(() => {
  if (!selectedId.value.startsWith('lxc:')) return null;
  const name = selectedId.value.replace('lxc:', '');
  return (
    nasState.lxcContainers.find(
      (c) =>
        c.name === name ||
        c.name === `lxcContainers/${name}` ||
        c.containerName === name
    ) || null
  );
});

const currentPool = computed<ZfsPool | null>(() => {
  if (!selectedId.value.startsWith('pool:')) return null;
  const name = selectedId.value.replace('pool:', '');
  return (
    nasState.pools.find(
      (p) =>
        p.name === name ||
        p.name === `zfsPools/${name}` ||
        (p.poolName || p.name.replace(/^zfsPools\//, '')) === name
    ) || null
  );
});

const currentDocker = computed<DockerApp | null>(() => {
  if (!selectedId.value.startsWith('docker:')) return null;
  const name = selectedId.value.replace('docker:', '');
  return (
    nasState.dockerApps.find(
      (a) =>
        a.name === name ||
        a.name === `dockerApps/${name}` ||
        a.appId === name ||
        a.title === name
    ) || null
  );
});

const isNode = computed(
  () =>
    selectedId.value === 'node:local' ||
    selectedId.value === 'node:disks' ||
    selectedId.value === 'node:shares' ||
    selectedId.value === 'node:identity'
);

const isBusy = ref(false);

// -----------------------------------------------------------------------------
// VM Operations
// -----------------------------------------------------------------------------
async function startVm() {
  if (!currentVm.value || isBusy.value) return;
  const vm = currentVm.value;
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": Start`, async () => {
      await services.kvm.startVirtualMachine(vm.name);
    });
    notify('success', `Virtual machine "${vm.vmName}" started`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to start VM: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function shutdownVm() {
  if (!currentVm.value || isBusy.value) return;
  const vm = currentVm.value;
  const ok = await confirmModal({
    title: `Shutdown "${vm.vmName}"?`,
    message: `Send an ACPI shutdown signal to "${vm.vmName}"?`,
    tone: 'warning',
    confirmText: 'Shutdown VM',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": ACPI Shutdown`, async () => {
      await services.kvm.stopVirtualMachine(vm.name, false);
    });
    notify('info', `Shutdown signal sent to "${vm.vmName}"`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to stop VM: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function forceStopVm() {
  if (!currentVm.value || isBusy.value) return;
  const vm = currentVm.value;
  const ok = await confirmModal({
    title: `Force Power Off "${vm.vmName}"?`,
    message: 'Forcibly terminating power is equivalent to pulling the power plug. Unsaved data and guest filesystems may become corrupted.',
    tone: 'danger',
    confirmText: 'Force Power Off',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": Force Power Off`, async () => {
      await services.kvm.stopVirtualMachine(vm.name, true);
    });
    notify('info', `Virtual machine "${vm.vmName}" power terminated`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to force stop VM: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function rebootVm() {
  if (!currentVm.value || isBusy.value) return;
  const vm = currentVm.value;
  const ok = await confirmModal({
    title: `Reboot "${vm.vmName}"?`,
    message: `Send a reboot signal to "${vm.vmName}"? Active guest sessions will be interrupted.`,
    tone: 'warning',
    confirmText: 'Reboot VM',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": Reboot`, async () => {
      await services.kvm.rebootVirtualMachine(vm.name, false);
    });
    notify('info', `Reboot signal sent to "${vm.vmName}"`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to reboot VM: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function deleteVm() {
  if (!currentVm.value || isBusy.value) return;
  const vm = currentVm.value;
  const runningWarn = vm.state === 'RUNNING'
    ? 'WARNING: This virtual machine is currently RUNNING and will be forcibly powered off.\n\n'
    : '';
  const confirmed = await confirmDelete({
    kind: 'Virtual Machine',
    name: vm.vmName,
    details: `${runningWarn}The virtual machine definition and guest configuration will be removed. Backing ZVols on the storage pool are preserved and can be deleted separately in Volumes.`,
    confirmText: 'Delete VM',
  });
  if (!confirmed.confirmed) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": Delete`, async () => {
      await services.kvm.deleteVirtualMachine(vm.name);
    });
    notify('warning', `Virtual machine "${vm.vmName}" deleted`);
    selectResource('node:vms');
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to delete VM: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

function popoutVmConsole() {
  if (!currentVm.value) return;
  const clean = currentVm.value.name.replace(/^virtualMachines\//, '');
  const url = `/vnc-console?vm=${encodeURIComponent(clean)}`;
  window.open(
    url,
    `vnc_${clean}`,
    'width=1024,height=768,location=no,toolbar=no,menubar=no,status=no,resizable=yes'
  );
}

async function pauseVm() {
  if (!currentVm.value || isBusy.value) return;
  const vm = currentVm.value;
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": Pause`, async () => {
      await services.kvm.pauseVirtualMachine(vm.name);
    });
    notify('info', `Virtual machine "${vm.vmName}" paused`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to pause VM: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function resumeVm() {
  if (!currentVm.value || isBusy.value) return;
  const vm = currentVm.value;
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": Resume`, async () => {
      await services.kvm.resumeVirtualMachine(vm.name);
    });
    notify('success', `Virtual machine "${vm.vmName}" resumed`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to resume VM: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

// Clone VM Modal State
const showCloneVmModal = ref(false);
const cloneForm = reactive({
  targetVmName: '',
  targetVmId: '',
  fullClone: true,
});

function openCloneVm() {
  if (!currentVm.value) return;
  cloneForm.targetVmName = `${currentVm.value.vmName}-clone`;
  cloneForm.targetVmId = toZfsSafeSlug(`${currentVm.value.vmName}-clone`);
  cloneForm.fullClone = true;
  showCloneVmModal.value = true;
}

async function submitCloneVm() {
  if (!currentVm.value || !cloneForm.targetVmName.trim() || isBusy.value) return;
  const vm = currentVm.value;
  const targetId = toZfsSafeSlug(cloneForm.targetVmId.trim() || cloneForm.targetVmName.trim());
  isBusy.value = true;
  try {
    await runTrackedTask(`VM "${vm.vmName}": Clone to "${cloneForm.targetVmName}"`, async () => {
      const targetPool =
        nasState.systemConfig?.mainPool ||
        nasState.pools[0]?.poolName ||
        nasState.pools[0]?.name.replace(/^zfsPools\//, '') ||
        'tank';
      await services.kvm.cloneVirtualMachine(
        vm.name,
        targetId,
        cloneForm.targetVmName.trim(),
        targetPool,
        !cloneForm.fullClone
      );
    });
    notify('success', `Cloned VM "${vm.vmName}" to "${cloneForm.targetVmName}"`);
    showCloneVmModal.value = false;
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Clone failed: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

function popoutLxcTerminal() {
  if (!currentLxc.value) return;
  const clean = currentLxc.value.name.replace(/^lxcContainers\//, '');
  const url = `/terminal?lxc=${encodeURIComponent(clean)}`;
  window.open(
    url,
    `lxc_terminal_${clean}`,
    'width=1000,height=650,location=no,toolbar=no,menubar=no,status=no,resizable=yes'
  );
}

function handleNav(tab: NavTab) {
  navigateTo(tab);
}

// -----------------------------------------------------------------------------
// LXC Operations
// -----------------------------------------------------------------------------
async function startLxc() {
  if (!currentLxc.value || isBusy.value) return;
  const ct = currentLxc.value;
  isBusy.value = true;
  try {
    await runTrackedTask(`LXC "${ct.containerName || ct.name}": Start`, async () => {
      await services.lxc.startContainer(ct.name);
    });
    notify('success', `Container "${ct.containerName || ct.name}" started`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to start container: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function stopLxc() {
  if (!currentLxc.value || isBusy.value) return;
  const ct = currentLxc.value;
  const label = ct.containerName || ct.name.replace(/^lxcContainers\//, '');
  const ok = await confirmModal({
    title: `Stop Container "${label}"?`,
    message: `Gracefully stop LXC container "${label}"?`,
    tone: 'warning',
    confirmText: 'Stop Container',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`LXC "${label}": Stop`, async () => {
      await services.lxc.stopContainer(ct.name);
    });
    notify('info', `Container "${label}" stopped`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to stop container: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function restartLxc() {
  if (!currentLxc.value || isBusy.value) return;
  const ct = currentLxc.value;
  const label = ct.containerName || ct.name.replace(/^lxcContainers\//, '');
  const ok = await confirmModal({
    title: `Reboot Container "${label}"?`,
    message: `Restart LXC container "${label}"? Running services inside the container will briefly stop.`,
    tone: 'warning',
    confirmText: 'Reboot Container',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`LXC "${label}": Reboot`, async () => {
      await services.lxc.restartContainer(ct.name);
    });
    notify('info', `Container "${label}" restarted`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to restart container: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function toggleFreezeLxc() {
  if (!currentLxc.value || isBusy.value) return;
  const ct = currentLxc.value;
  const isFrozen = ct.state === 'FROZEN';
  isBusy.value = true;
  try {
    await runTrackedTask(`LXC "${ct.containerName || ct.name}": ${isFrozen ? 'Unfreeze' : 'Freeze'}`, async () => {
      if (isFrozen) {
        await services.lxc.startContainer(ct.name);
      } else {
        await services.lxc.freezeContainer(ct.name);
      }
    });
    notify('info', `Container "${ct.containerName || ct.name}" ${isFrozen ? 'unfrozen' : 'frozen'}`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Action failed: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function deleteLxc() {
  if (!currentLxc.value || isBusy.value) return;
  const ct = currentLxc.value;
  const clean = ct.containerName || ct.name.replace(/^lxcContainers\//, '');
  const confirmed = await confirmDelete({
    kind: 'LXC Container',
    name: clean,
    details: 'The container root filesystem, state, and host configuration will be destroyed.',
    confirmText: 'Delete Container',
  });
  if (!confirmed.confirmed) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`LXC "${clean}": Delete`, async () => {
      await services.lxc.deleteContainer(ct.name);
    });
    notify('warning', `LXC container "${clean}" deleted`);
    selectResource('node:lxc');
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to delete container: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

// -----------------------------------------------------------------------------
// Docker Operations
// -----------------------------------------------------------------------------
async function startDocker() {
  if (!currentDocker.value || isBusy.value) return;
  const app = currentDocker.value;
  const appDisplayName = app.title || app.appId || app.name.replace(/^dockerApps\//, '');
  isBusy.value = true;
  try {
    await runTrackedTask(`App "${appDisplayName}": Start`, async () => {
      await services.apps.startApp(app.name);
    });
    notify('success', `Application "${appDisplayName}" started`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to start app: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function stopDocker() {
  if (!currentDocker.value || isBusy.value) return;
  const app = currentDocker.value;
  const appDisplayName = app.title || app.appId || app.name.replace(/^dockerApps\//, '');
  const ok = await confirmModal({
    title: `Stop "${appDisplayName}"?`,
    message: `Stop all containers in application stack "${appDisplayName}"?`,
    tone: 'warning',
    confirmText: 'Stop App',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`App "${appDisplayName}": Stop`, async () => {
      await services.apps.stopApp(app.name);
    });
    notify('info', `Application "${appDisplayName}" stopped`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to stop app: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function restartDocker() {
  if (!currentDocker.value || isBusy.value) return;
  const app = currentDocker.value;
  const appDisplayName = app.title || app.appId || app.name.replace(/^dockerApps\//, '');
  const ok = await confirmModal({
    title: `Restart "${appDisplayName}"?`,
    message: `Restart all containers in application stack "${appDisplayName}"?`,
    tone: 'warning',
    confirmText: 'Restart App',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`App "${appDisplayName}": Restart`, async () => {
      await services.apps.restartApp(app.name);
    });
    notify('info', `Application "${appDisplayName}" restarted`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to restart app: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function deleteDocker() {
  if (!currentDocker.value || isBusy.value) return;
  const app = currentDocker.value;
  const appDisplayName = app.title || app.appId || app.name.replace(/^dockerApps\//, '');
  const confirmed = await confirmDelete({
    kind: 'Docker Application',
    name: appDisplayName,
    details: 'The Docker Compose service stack, containers and virtual network will be removed.',
    confirmText: 'Delete App',
    checkbox: {
      label: 'Also permanently delete application persistent volumes and data (-v)',
      checked: false,
    },
  });
  if (!confirmed.confirmed) return;
  const purgeVolumes = Boolean(confirmed.checkboxChecked);
  isBusy.value = true;
  try {
    await runTrackedTask(`App "${appDisplayName}": Delete`, async () => {
      await services.apps.deleteApp(app.name, purgeVolumes);
    });
    notify('warning', `Application "${appDisplayName}" deleted`);
    selectResource('node:docker');
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to delete app: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function upgradeDocker() {
  if (!currentDocker.value || isBusy.value) return;
  const app = currentDocker.value;
  const appDisplayName = app.title || app.appId || app.name.replace(/^dockerApps\//, '');
  const ok = await confirmModal({
    title: `Upgrade "${appDisplayName}"?`,
    message: `Pull the latest container images and recreate running services for "${appDisplayName}"? Active connections will be briefly interrupted during redeployment.`,
    tone: 'warning',
    confirmText: 'Upgrade App',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`App "${appDisplayName}": Upgrade`, async () => {
      await services.apps.upgradeApp(app.name, true);
    });
    notify('success', `Upgrade completed for "${appDisplayName}"`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to upgrade app: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

// -----------------------------------------------------------------------------
// Storage Pool Operations
// -----------------------------------------------------------------------------
const isMainPool = computed(() => {
  if (!currentPool.value) return false;
  const name = currentPool.value.poolName || currentPool.value.name.replace(/^zfsPools\//, '');
  return nasState.systemConfig?.mainPool === name;
});

async function scrubPool() {
  if (!currentPool.value || isBusy.value) return;
  const pool = currentPool.value;
  const label = pool.poolName || pool.name.replace(/^zfsPools\//, '');
  const ok = await confirmModal({
    title: `Start Scrub on "${label}"?`,
    message: `Verify all data checksums across pool "${label}"? Disk I/O may increase while the scrub runs.`,
    tone: 'info',
    confirmText: 'Start Scrub',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`ZFS Pool "${label}": Start Scrub`, async () => {
      await services.zfs.scrubPool(pool.name);
    });
    notify('success', `Scrub started on pool "${label}"`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to scrub pool: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function setMainPool() {
  if (!currentPool.value || isBusy.value) return;
  const pool = currentPool.value;
  const name = pool.poolName || pool.name.replace(/^zfsPools\//, '');
  const ok = await confirmModal({
    title: `Set "${name}" as Main System Pool?`,
    message: `Designate "${name}" as the primary storage pool for Docker apps, LXC containers, and system state (${name}/.nas-system)?`,
    tone: 'info',
    confirmText: 'Set as Main Pool',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`System: Set Main Pool to "${name}"`, async () => {
      await services.system.selectMainPool(name, true);
    });
    notify('success', `Designated "${name}" as main storage pool`);
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to set main pool: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function exportPool() {
  if (!currentPool.value || isBusy.value) return;
  const pool = currentPool.value;
  const name = pool.poolName || pool.name.replace(/^zfsPools\//, '');
  const blast = computeStorageBlastRadius(name);
  const detailsParts: string[] = [];
  if (isMainPool.value) {
    detailsParts.push('WARNING: This is the MAIN SYSTEM POOL. Exporting it will interrupt Docker applications, LXC containers, and system storage.');
  }
  if (blast.hasDependencies) {
    detailsParts.push(`ACTIVE DEPENDENCIES DETECTED:\n${blast.summaryWarning}`);
  }
  detailsParts.push('The pool will be unmounted and detached from this host. No data is deleted and you can re-import it later.');
  const ok = await confirmModal({
    title: `Export ZFS Pool "${name}"?`,
    message: detailsParts.join('\n\n'),
    tone: isMainPool.value || blast.hasDependencies ? 'danger' : 'warning',
    confirmText: 'Export Pool',
  });
  if (!ok) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`ZFS Pool "${name}": Export`, async () => {
      await services.zfs.exportPool(pool.name);
    });
    notify('info', `Pool "${name}" exported`);
    selectResource('node:pools');
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to export pool: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

async function destroyPool() {
  if (!currentPool.value || isBusy.value) return;
  const pool = currentPool.value;
  const name = pool.poolName || pool.name.replace(/^zfsPools\//, '');
  const blast = computeStorageBlastRadius(name);
  const details = blast.hasDependencies
    ? `CRITICAL DANGER: ALL DATA, DATASETS, AND VOLUMES ON THIS POOL WILL BE PERMANENTLY DESTROYED.\n\nACTIVE DEPENDENCIES DETECTED:\n${blast.summaryWarning}`
    : 'CRITICAL DANGER: ALL DATA, DATASETS, AND VOLUMES ON THIS POOL WILL BE PERMANENTLY DESTROYED.';
  const confirmed = await confirmDelete({
    kind: 'Pool',
    name,
    details,
    confirmText: 'Destroy Pool Permanently',
  });
  if (!confirmed.confirmed) return;
  isBusy.value = true;
  try {
    await runTrackedTask(`ZFS Pool "${name}": Destroy`, async () => {
      await services.zfs.deletePool(pool.name, true);
    });
    notify('warning', `ZFS pool "${name}" destroyed`);
    selectResource('node:pools');
    await refreshAllData();
  } catch (err: any) {
    notify('error', `Failed to destroy pool: ${err.message}`);
  } finally {
    isBusy.value = false;
  }
}

function popoutHostTerminal() {
  window.open(
    '/terminal',
    'host_terminal',
    'width=1000,height=650,location=no,toolbar=no,menubar=no,status=no,resizable=yes'
  );
}
</script>

<template>
  <div class="action-ribbon">
    <!-- Ribbon Left: Resource Identity, Status Bullet & Live Telemetry -->
    <div class="ribbon-identity">
      <!-- VM Identity -->
      <template v-if="currentVm">
        <button
          class="btn btn-xs btn-ghost ribbon-back-btn has-tooltip tooltip-left"
          data-tooltip="Back to Virtual Machines"
          aria-label="Back to Virtual Machines"
          @click="selectResource('node:vms'); handleNav('kvm')"
        >
          <MdiIcon :path="mdiArrowLeft" size="16" />
        </button>
        <div class="ribbon-icon-avatar">
          <img
            v-if="getVmIcon(currentVm) && !failedVmIcons[currentVm.name]"
            :src="getVmIcon(currentVm)"
            :alt="currentVm.vmName"
            class="ribbon-avatar-img"
            @error="failedVmIcons[currentVm.name] = true"
          />
          <MdiIcon v-else :path="mdiMonitor" size="16" style="color: var(--text-secondary)" />
        </div>
        <MdiIcon
          :path="mdiCircle"
          size="9"
          :style="{
            color:
              currentVm.state === 'RUNNING'
                ? 'var(--success)'
                : currentVm.state === 'PAUSED'
                ? 'var(--warning)'
                : 'var(--text-muted)',
          }"
          :title="`Status: ${(currentVm.state || 'STOPPED').toLowerCase()}`"
        />
        <span class="ribbon-name">{{ currentVm.vmName }}</span>
      </template>

      <!-- LXC Identity -->
      <template v-else-if="currentLxc">
        <button
          class="btn btn-xs btn-ghost ribbon-back-btn has-tooltip tooltip-left"
          data-tooltip="Back to LXC Containers"
          aria-label="Back to LXC Containers"
          @click="selectResource('node:lxc'); handleNav('lxc')"
        >
          <MdiIcon :path="mdiArrowLeft" size="16" />
        </button>
        <div class="ribbon-icon-avatar">
          <img
            v-if="getLxcContainerIcon(currentLxc) && !failedLxcIcons[currentLxc.name]"
            :src="getLxcContainerIcon(currentLxc)"
            :alt="currentLxc.containerName"
            class="ribbon-avatar-img"
            @error="failedLxcIcons[currentLxc.name] = true"
          />
          <MdiIcon v-else :path="mdiCubeOutline" size="16" style="color: var(--text-secondary)" />
        </div>
        <MdiIcon
          v-if="currentLxc.state === 'FROZEN'"
          :path="mdiSnowflake"
          size="11"
          style="color: var(--info)"
          title="Status: frozen"
        />
        <MdiIcon
          v-else
          :path="mdiCircle"
          size="9"
          :style="{
            color: currentLxc.state === 'RUNNING' ? 'var(--success)' : 'var(--text-muted)',
          }"
          :title="`Status: ${(currentLxc.state || 'STOPPED').toLowerCase()}`"
        />
        <span class="ribbon-name">{{ currentLxc.containerName || currentLxc.name.replace('lxcContainers/', '') }}</span>
      </template>

      <!-- Pool Identity -->
      <template v-else-if="currentPool">
        <button
          class="btn btn-xs btn-ghost ribbon-back-btn has-tooltip tooltip-left"
          data-tooltip="Back to Storage Pools"
          aria-label="Back to Storage Pools"
          @click="selectResource('node:pools'); handleNav('storage-pools')"
        >
          <MdiIcon :path="mdiArrowLeft" size="16" />
        </button>
        <MdiIcon :path="mdiDatabase" size="16" style="color: var(--text-secondary)" />
        <MdiIcon
          :path="mdiCircle"
          size="9"
          :style="{
            color:
              currentPool.state === 'ONLINE'
                ? 'var(--success)'
                : currentPool.state === 'DEGRADED'
                ? 'var(--warning)'
                : 'var(--danger)',
          }"
          :title="`Status: ${(currentPool.state || 'ONLINE').toLowerCase()}`"
        />
        <span class="ribbon-name">{{ currentPool.poolName || currentPool.name }}</span>
      </template>

      <!-- Docker Identity -->
      <template v-else-if="currentDocker">
        <button
          class="btn btn-xs btn-ghost ribbon-back-btn has-tooltip tooltip-left"
          data-tooltip="Back to Docker Applications"
          aria-label="Back to Docker Applications"
          @click="selectResource('node:docker'); handleNav('docker')"
        >
          <MdiIcon :path="mdiArrowLeft" size="16" />
        </button>
        <div class="ribbon-icon-avatar">
          <img
            v-if="getDockerAppIcon(currentDocker) && !failedDockerIcons[currentDocker.name]"
            :src="getDockerAppIcon(currentDocker)"
            :alt="currentDocker.title || currentDocker.appId"
            class="ribbon-avatar-img"
            @error="failedDockerIcons[currentDocker.name] = true"
          />
          <MdiIcon v-else :path="mdiDocker" size="16" style="color: var(--text-secondary)" />
        </div>
        <MdiIcon
          :path="mdiCircle"
          size="9"
          :style="{
            color:
              currentDocker.state === 'RUNNING'
                ? 'var(--success)'
                : currentDocker.state === 'PARTIALLY_RUNNING'
                ? 'var(--warning)'
                : 'var(--text-muted)',
          }"
          :title="`Status: ${(currentDocker.state || 'STOPPED').toLowerCase()}`"
        />
        <span class="ribbon-name">{{ currentDocker.title || currentDocker.appId || currentDocker.name.replace(/^dockerApps\//, '') }}</span>
      </template>

      <!-- Collection / Node Section Identity -->
      <template v-else-if="nasState.activeTab === 'kvm'">
        <MdiIcon :path="mdiMonitor" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">Virtual Machines</span>
      </template>
      <template v-else-if="nasState.activeTab === 'lxc'">
        <MdiIcon :path="mdiCubeOutline" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">LXC Containers</span>
      </template>
      <template v-else-if="nasState.activeTab === 'docker'">
        <MdiIcon :path="mdiLayers" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">Applications</span>
      </template>
      <template
        v-else-if="
          nasState.activeTab === 'storage-pools' ||
          nasState.activeTab === 'storage-disks' ||
          nasState.activeTab === 'storage-datasets' ||
          nasState.activeTab === 'storage-volumes' ||
          nasState.activeTab === 'zfs'
        "
      >
        <MdiIcon :path="mdiDatabase" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">Storage</span>
      </template>
      <template
        v-else-if="
          nasState.activeTab === 'shares' ||
          nasState.activeTab === 'shares-cifs' ||
          nasState.activeTab === 'shares-webdav'
        "
      >
        <MdiIcon :path="mdiFolderNetwork" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">Network Shares</span>
      </template>
      <template v-else-if="nasState.activeTab === 'identity'">
        <MdiIcon :path="mdiAccountGroup" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">Users & Groups</span>
      </template>
      <template v-else-if="nasState.activeTab === 'cron'">
        <MdiIcon :path="mdiCalendarClock" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">Scheduled Tasks</span>
      </template>
      <template v-else-if="nasState.activeTab === 'prerequisites'">
        <MdiIcon :path="mdiCheckDecagram" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">System Prerequisites</span>
      </template>
      <template v-else>
        <MdiIcon :path="mdiServer" size="16" style="color: var(--text-secondary)" />
        <span class="ribbon-name">{{ nasState.systemTelemetry?.host?.hostname || 'nas01' }}</span>
      </template>
    </div>

    <!-- Ribbon Center: Unified Component & Section Tabs -->
    <div class="ribbon-tabs">
      <!-- VM Subtabs -->
      <template v-if="currentVm">
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.vmSubTab === 'summary' }"
          @click="nasState.vmSubTab = 'summary'"
        >
          <MdiIcon :path="mdiInformationOutline" size="14" />
          <span>Summary</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.vmSubTab === 'console' }"
          @click="nasState.vmSubTab = 'console'"
        >
          <MdiIcon :path="mdiConsole" size="14" />
          <span>Console</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.vmSubTab === 'configuration' || nasState.vmSubTab === 'hardware' }"
          @click="nasState.vmSubTab = 'configuration'"
        >
          <MdiIcon :path="mdiCogOutline" size="14" />
          <span>Configuration</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.vmSubTab === 'snapshots' }"
          @click="nasState.vmSubTab = 'snapshots'"
        >
          <MdiIcon :path="mdiCamera" size="14" />
          <span>Snapshots</span>
        </button>
      </template>

      <!-- LXC Subtabs -->
      <template v-else-if="currentLxc">
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.lxcSubTab === 'summary' }"
          @click="nasState.lxcSubTab = 'summary'"
        >
          <MdiIcon :path="mdiInformationOutline" size="14" />
          <span>Summary</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.lxcSubTab === 'console' || nasState.lxcSubTab === 'terminal' }"
          @click="nasState.lxcSubTab = 'console'"
        >
          <MdiIcon :path="mdiConsole" size="14" />
          <span>Console</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.lxcSubTab === 'configuration' || nasState.lxcSubTab === 'mounts' }"
          @click="nasState.lxcSubTab = 'configuration'"
        >
          <MdiIcon :path="mdiCogOutline" size="14" />
          <span>Configuration</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.lxcSubTab === 'logs' }"
          @click="nasState.lxcSubTab = 'logs'"
        >
          <MdiIcon :path="mdiFileDocumentOutline" size="14" />
          <span>Logs</span>
        </button>
      </template>

      <!-- Docker App Subtabs -->
      <template v-else-if="currentDocker">
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.dockerSubTab === 'summary' }"
          @click="nasState.dockerSubTab = 'summary'"
        >
          <MdiIcon :path="mdiInformationOutline" size="14" />
          <span>Summary</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.dockerSubTab === 'console' }"
          @click="nasState.dockerSubTab = 'console'"
        >
          <MdiIcon :path="mdiConsole" size="14" />
          <span>Console</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.dockerSubTab === 'configuration' || nasState.dockerSubTab === 'compose' }"
          @click="nasState.dockerSubTab = 'configuration'"
        >
          <MdiIcon :path="mdiCogOutline" size="14" />
          <span>Configuration</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.dockerSubTab === 'containers' }"
          @click="nasState.dockerSubTab = 'containers'"
        >
          <MdiIcon :path="mdiLayers" size="14" />
          <span>Containers</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.dockerSubTab === 'logs' }"
          @click="nasState.dockerSubTab = 'logs'"
        >
          <MdiIcon :path="mdiFileDocumentOutline" size="14" />
          <span>Logs</span>
        </button>
      </template>

      <!-- Pool Subtabs -->
      <template v-else-if="currentPool">
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.poolSubTab === 'summary' }"
          @click="nasState.poolSubTab = 'summary'"
        >
          <MdiIcon :path="mdiInformationOutline" size="14" />
          <span>Summary</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.poolSubTab === 'datasets' }"
          @click="nasState.poolSubTab = 'datasets'"
        >
          <MdiIcon :path="mdiFolderOutline" size="14" />
          <span>Datasets</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.poolSubTab === 'volumes' }"
          @click="nasState.poolSubTab = 'volumes'"
        >
          <MdiIcon :path="mdiHarddisk" size="14" />
          <span>Volumes</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.poolSubTab === 'topology' }"
          @click="nasState.poolSubTab = 'topology'"
        >
          <MdiIcon :path="mdiLayers" size="14" />
          <span>Topology</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.poolSubTab === 'config' }"
          @click="nasState.poolSubTab = 'config'"
        >
          <MdiIcon :path="mdiCogOutline" size="14" />
          <span>Configuration</span>
        </button>
      </template>

      <!-- Storage Collection Subtabs -->
      <template
        v-else-if="
          nasState.activeTab === 'storage-pools' ||
          nasState.activeTab === 'storage-disks' ||
          nasState.activeTab === 'storage-datasets' ||
          nasState.activeTab === 'storage-volumes' ||
          nasState.activeTab === 'zfs'
        "
      >
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.activeTab === 'storage-pools' || nasState.activeTab === 'zfs' }"
          @click="handleNav('storage-pools')"
        >
          <span>Pools ({{ nasState.pools.length }})</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.activeTab === 'storage-disks' }"
          @click="handleNav('storage-disks')"
        >
          <span>Disks ({{ nasState.disks.length }})</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.activeTab === 'storage-datasets' }"
          @click="handleNav('storage-datasets')"
        >
          <span>Datasets</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.activeTab === 'storage-volumes' }"
          @click="handleNav('storage-volumes')"
        >
          <span>Volumes</span>
        </button>
      </template>

      <!-- Shares Collection Subtabs -->
      <template
        v-else-if="
          nasState.activeTab === 'shares' ||
          nasState.activeTab === 'shares-cifs' ||
          nasState.activeTab === 'shares-webdav'
        "
      >
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.activeTab === 'shares' || nasState.activeTab === 'shares-cifs' }"
          @click="handleNav('shares-cifs')"
        >
          <span>SMB / CIFS ({{ nasState.cifsShares.length }})</span>
        </button>
        <button
          class="ribbon-tab-btn"
          :class="{ active: nasState.activeTab === 'shares-webdav' }"
          @click="handleNav('shares-webdav')"
        >
          <span>WebDAV ({{ nasState.webdavShares.length }})</span>
        </button>
      </template>
    </div>

    <!-- Ribbon Right: Unified Contextual Icon Action Buttons -->
    <div class="ribbon-actions">
      <!-- VM Action Buttons -->
      <template v-if="currentVm">
        <button
          v-if="currentVm.state === 'PAUSED'"
          class="btn btn-icon-action btn-success has-tooltip"
          :disabled="isBusy"
          data-tooltip="Resume Virtual Machine"
          aria-label="Resume"
          @click="resumeVm"
        >
          <MdiIcon :path="mdiPlay" size="18" />
        </button>
        <button
          v-else-if="currentVm.state !== 'RUNNING'"
          class="btn btn-icon-action btn-success has-tooltip"
          :disabled="isBusy"
          data-tooltip="Start Virtual Machine"
          aria-label="Start"
          @click="startVm"
        >
          <MdiIcon :path="mdiPlay" size="18" />
        </button>

        <button
          v-if="currentVm.state === 'RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Pause Virtual Machine"
          aria-label="Pause"
          @click="pauseVm"
        >
          <MdiIcon :path="mdiPause" size="18" />
        </button>

        <button
          v-if="currentVm.state === 'RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Shutdown (ACPI)"
          aria-label="Shutdown"
          @click="shutdownVm"
        >
          <MdiIcon :path="mdiPower" size="18" />
        </button>

        <button
          v-if="currentVm.state === 'RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Force Power Off"
          aria-label="Stop"
          @click="forceStopVm"
        >
          <MdiIcon :path="mdiStop" size="18" />
        </button>

        <button
          v-if="currentVm.state === 'RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Reboot Virtual Machine"
          aria-label="Reboot"
          @click="rebootVm"
        >
          <MdiIcon :path="mdiRestart" size="18" />
        </button>

        <button
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Clone Virtual Machine"
          aria-label="Clone"
          @click="openCloneVm"
        >
          <MdiIcon :path="mdiContentCopy" size="18" />
        </button>

        <button
          class="btn btn-icon-action btn-secondary has-tooltip tooltip-right"
          data-tooltip="Open Console in New Window"
          aria-label="Console Pop-out"
          @click="popoutVmConsole"
        >
          <MdiIcon :path="mdiOpenInNew" size="18" />
        </button>

        <span class="ribbon-action-divider" aria-hidden="true" />

        <button
          class="btn btn-icon-action btn-danger has-tooltip tooltip-right"
          :disabled="isBusy"
          data-tooltip="Delete Virtual Machine"
          aria-label="Delete"
          @click="deleteVm"
        >
          <MdiIcon :path="mdiTrashCanOutline" size="18" />
        </button>
      </template>

      <!-- LXC Action Buttons -->
      <template v-else-if="currentLxc">
        <button
          v-if="currentLxc.state !== 'RUNNING' && currentLxc.state !== 'FROZEN'"
          class="btn btn-icon-action btn-success has-tooltip"
          :disabled="isBusy"
          data-tooltip="Start Container"
          aria-label="Start"
          @click="startLxc"
        >
          <MdiIcon :path="mdiPlay" size="18" />
        </button>

        <button
          v-if="currentLxc.state === 'RUNNING' || currentLxc.state === 'FROZEN'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          :data-tooltip="currentLxc.state === 'FROZEN' ? 'Unfreeze Container' : 'Freeze Container'"
          :aria-label="currentLxc.state === 'FROZEN' ? 'Unfreeze' : 'Freeze'"
          @click="toggleFreezeLxc"
        >
          <MdiIcon :path="currentLxc.state === 'FROZEN' ? mdiPlay : mdiSnowflake" size="18" />
        </button>

        <button
          v-if="currentLxc.state === 'RUNNING' || currentLxc.state === 'FROZEN'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Stop Container"
          aria-label="Stop"
          @click="stopLxc"
        >
          <MdiIcon :path="mdiStop" size="18" />
        </button>

        <button
          v-if="currentLxc.state === 'RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Reboot Container"
          aria-label="Reboot"
          @click="restartLxc"
        >
          <MdiIcon :path="mdiRestart" size="18" />
        </button>

        <button
          v-if="currentLxc.state === 'RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip tooltip-right"
          data-tooltip="Open Shell in New Window"
          aria-label="Console Pop-out"
          @click="popoutLxcTerminal"
        >
          <MdiIcon :path="mdiOpenInNew" size="18" />
        </button>

        <span class="ribbon-action-divider" aria-hidden="true" />

        <button
          class="btn btn-icon-action btn-danger has-tooltip tooltip-right"
          :disabled="isBusy"
          data-tooltip="Delete Container"
          aria-label="Delete"
          @click="deleteLxc"
        >
          <MdiIcon :path="mdiTrashCanOutline" size="18" />
        </button>
      </template>

      <!-- Storage Pool Action Buttons -->
      <template v-else-if="currentPool">
        <button
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Start ZFS Scrub"
          aria-label="Scrub"
          @click="scrubPool"
        >
          <MdiIcon :path="mdiDatabaseSync" size="18" />
        </button>

        <button
          v-if="!isMainPool && !nasState.systemConfig?.mainPool"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Set as Main Pool"
          aria-label="Set Main Pool"
          @click="setMainPool"
        >
          <MdiIcon :path="mdiDatabaseCheck" size="18" />
        </button>

        <button
          class="btn btn-icon-action btn-secondary has-tooltip tooltip-right"
          :disabled="isBusy"
          data-tooltip="Export Pool"
          aria-label="Export"
          @click="exportPool"
        >
          <MdiIcon :path="mdiExport" size="18" />
        </button>

        <span class="ribbon-action-divider" aria-hidden="true" />

        <button
          class="btn btn-icon-action btn-danger has-tooltip tooltip-right"
          :disabled="isBusy"
          data-tooltip="Destroy Pool"
          aria-label="Destroy"
          @click="destroyPool"
        >
          <MdiIcon :path="mdiTrashCanOutline" size="18" />
        </button>
      </template>

      <!-- Docker App Action Buttons -->
      <template v-else-if="currentDocker">
        <button
          v-if="currentDocker.state !== 'RUNNING'"
          class="btn btn-icon-action btn-success has-tooltip"
          :disabled="isBusy"
          data-tooltip="Start Application"
          aria-label="Start"
          @click="startDocker"
        >
          <MdiIcon :path="mdiPlay" size="18" />
        </button>

        <button
          v-if="currentDocker.state === 'RUNNING' || currentDocker.state === 'PARTIALLY_RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Stop Application"
          aria-label="Stop"
          @click="stopDocker"
        >
          <MdiIcon :path="mdiStop" size="18" />
        </button>

        <button
          v-if="currentDocker.state === 'RUNNING' || currentDocker.state === 'PARTIALLY_RUNNING'"
          class="btn btn-icon-action btn-secondary has-tooltip"
          :disabled="isBusy"
          data-tooltip="Restart Application"
          aria-label="Restart"
          @click="restartDocker"
        >
          <MdiIcon :path="mdiRestart" size="18" />
        </button>

        <a
          v-if="currentDocker.webUiUrl"
          :href="resolveWebUrl(currentDocker.webUiUrl)"
          target="_blank"
          rel="noopener noreferrer"
          class="btn btn-icon-action btn-secondary has-tooltip"
          data-tooltip="Open Web UI"
          aria-label="Web UI"
        >
          <MdiIcon :path="mdiOpenInNew" size="18" />
        </a>

        <button
          class="btn btn-icon-action btn-secondary has-tooltip tooltip-right"
          :disabled="isBusy"
          data-tooltip="Upgrade Application"
          aria-label="Upgrade"
          @click="upgradeDocker"
        >
          <MdiIcon :path="mdiUpdate" size="18" />
        </button>

        <span class="ribbon-action-divider" aria-hidden="true" />

        <button
          class="btn btn-icon-action btn-danger has-tooltip tooltip-right"
          :disabled="isBusy"
          data-tooltip="Delete Application"
          aria-label="Delete"
          @click="deleteDocker"
        >
          <MdiIcon :path="mdiTrashCanOutline" size="18" />
        </button>
      </template>
    </div>

    <!-- Clone VM Modal -->
    <div v-if="showCloneVmModal && currentVm" class="modal-backdrop" @click.self="showCloneVmModal = false">
      <div class="modal-card" style="max-width: 460px">
        <div class="modal-header">
          <h3 class="modal-title">Clone VM: {{ currentVm.vmName }}</h3>
          <button class="btn btn-xs btn-ghost" @click="showCloneVmModal = false">
            <MdiIcon :path="mdiClose" size="16" />
          </button>
        </div>
        <div class="modal-body" style="display: flex; flex-direction: column; gap: 14px; padding: 16px 20px">
          <div style="display: flex; flex-direction: column; gap: 6px">
            <label style="font-size: 12px; font-weight: 600; color: var(--text-secondary)">Target VM Name</label>
            <input
              v-model="cloneForm.targetVmName"
              type="text"
              class="input"
              placeholder="e.g. debian-server-clone"
              @input="cloneForm.targetVmId = toZfsSafeSlug(cloneForm.targetVmName)"
            />
          </div>
          <label style="display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer">
            <input v-model="cloneForm.fullClone" type="checkbox" />
            <span>Full Clone (independent copy of virtual disks)</span>
          </label>
        </div>
        <div class="modal-footer" style="padding: 12px 20px; display: flex; justify-content: flex-end; gap: 8px">
          <button class="btn btn-sm btn-secondary" @click="showCloneVmModal = false">Cancel</button>
          <button class="btn btn-sm btn-primary" :disabled="!cloneForm.targetVmName.trim() || isBusy" @click="submitCloneVm">
            Clone VM
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.action-ribbon {
  position: relative;
  z-index: 30;
  min-height: 48px;
  background: var(--bg-surface);
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 16px;
  flex-shrink: 0;
  gap: 14px;
  flex-wrap: nowrap;
}

.ribbon-identity {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-shrink: 0;
}

.ribbon-back-btn {
  width: 32px;
  height: 32px;
  padding: 0;
  border-radius: 7px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--text-secondary);
}

.ribbon-name {
  font-weight: 600;
  font-size: 14.5px;
  letter-spacing: -0.015em;
  color: var(--text-primary);
  max-width: 240px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ribbon-metric {
  color: var(--text-secondary);
  background: var(--bg-base);
  border: 1px solid var(--border-subtle);
  border-radius: 4px;
  padding: 1px 7px;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

@media (max-width: 1180px) {
  .ribbon-metric {
    display: none;
  }
}

@media (max-width: 820px) {
  .action-ribbon {
    flex-wrap: wrap;
    padding: 6px 12px;
  }
}

.ribbon-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  overflow-x: auto;
  min-width: 0;
  flex: 1;
  scrollbar-width: none;
}

.ribbon-tabs::-webkit-scrollbar {
  display: none;
}

.ribbon-tab-btn {
  background: transparent;
  border: none;
  border-bottom: 2px solid transparent;
  color: var(--text-secondary);
  font-size: 13px;
  font-weight: 500;
  height: 48px;
  padding: 0 12px;
  border-radius: 0;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  transition: color 0.12s ease, border-color 0.12s ease, background-color 0.12s ease;
  white-space: nowrap;
}

.ribbon-tab-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.ribbon-tab-btn.active {
  background: transparent;
  color: var(--accent-primary);
  border-bottom-color: var(--accent-primary);
  font-weight: 600;
}

.ribbon-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
  margin-left: auto;
  padding: 2px 0;
}

.ribbon-action-divider {
  width: 1px;
  height: 20px;
  background: var(--border-subtle);
  margin: 0 2px;
  flex-shrink: 0;
}

.ribbon-actions .btn-icon-action {
  width: 34px;
  height: 34px;
  min-width: 34px;
  padding: 0;
  border-radius: 8px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  text-decoration: none !important;
  box-shadow: none;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.ribbon-actions .btn-icon-action:hover:not(:disabled) {
  border-color: var(--border-strong);
}

.ribbon-actions .btn-success {
  background: var(--btn-bg);
  color: var(--success-text);
  border-color: var(--btn-border);
}

.ribbon-actions .btn-success:hover:not(:disabled) {
  background: var(--success-bg);
  border-color: var(--success-border);
  color: var(--success-text);
}

.ribbon-actions .btn-danger {
  background: var(--btn-bg);
  color: var(--text-muted);
  border-color: var(--btn-border);
}

.ribbon-actions .btn-danger:hover:not(:disabled) {
  background: var(--danger-bg);
  color: var(--danger-text);
  border-color: var(--danger-border);
}

.ribbon-actions .btn-secondary {
  background: var(--btn-bg);
  border: 1px solid var(--btn-border);
  color: var(--btn-text);
}

.ribbon-actions .btn-secondary:hover:not(:disabled) {
  background: var(--btn-hover-bg);
  border-color: var(--border-strong);
}

/* Instant Crisp Hover Tooltips */
.has-tooltip {
  position: relative;
}

.has-tooltip::after {
  content: attr(data-tooltip);
  position: absolute;
  top: calc(100% + 7px);
  left: 50%;
  transform: translateX(-50%) translateY(-3px);
  background: var(--bg-elevated);
  color: var(--text-primary);
  border: 1px solid var(--border-strong);
  border-radius: 6px;
  padding: 5px 10px;
  font-size: 12px;
  font-weight: 600;
  line-height: 1.2;
  white-space: nowrap;
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.32);
  opacity: 0;
  visibility: hidden;
  pointer-events: none;
  z-index: 60;
  transition: opacity 0.12s ease 0.08s, transform 0.12s ease 0.08s, visibility 0.12s ease 0.08s;
}

.has-tooltip.tooltip-right::after {
  left: auto;
  right: 0;
  transform: translateY(-3px);
}

.has-tooltip.tooltip-left::after {
  left: 0;
  right: auto;
  transform: translateY(-3px);
}

.has-tooltip:hover::after,
.has-tooltip:focus-visible::after {
  opacity: 1;
  visibility: visible;
  transform: translateX(-50%) translateY(0);
}

.has-tooltip.tooltip-right:hover::after,
.has-tooltip.tooltip-right:focus-visible::after,
.has-tooltip.tooltip-left:hover::after,
.has-tooltip.tooltip-left:focus-visible::after {
  transform: translateY(0);
}

.font-xs {
  font-size: 11.5px;
}

.ribbon-icon-avatar {
  width: 20px;
  height: 20px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.06);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  flex-shrink: 0;
  border: 1px solid var(--border-subtle);
}

.ribbon-avatar-img {
  width: 16px;
  height: 16px;
  object-fit: contain;
}
</style>
