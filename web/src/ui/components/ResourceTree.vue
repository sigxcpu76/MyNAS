<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue';
import {
  mdiAccountGroup,
  mdiCalendarClock,
  mdiCheckCircle,
  mdiChevronDown,
  mdiChevronRight,
  mdiCircle,
  mdiClose,
  mdiCubeOutline,
  mdiDatabase,
  mdiDisc,
  mdiDocker,
  mdiFolderNetwork,
  mdiHarddisk,
  mdiLayers,
  mdiMagnify,
  mdiMonitor,
  mdiServer,
  mdiSnowflake,
  mdiWeb,
} from '@mdi/js';
import MdiIcon from './MdiIcon.vue';
import {
  getModuleAvailability,
  nasState,
  type NavTab,
  selectResource,
} from '../store';
import { navigateTo } from '../router';
import { getDockerAppIcon, getLxcContainerIcon, getVmIcon } from '../utils/appIcons';

const searchQuery = ref('');
const searchInputRef = ref<HTMLInputElement | null>(null);
const failedVmIcons = ref<Record<string, boolean>>({});
const failedLxcIcons = ref<Record<string, boolean>>({});
const failedDockerIcons = ref<Record<string, boolean>>({});

// Tree collapse states (open main sections by default for immediate visibility)
const openSections = ref<Record<string, boolean>>({
  storage: true,
  vms: true,
  lxc: true,
  docker: true,
  shares: true,
  access: false,
});

function toggleSection(sec: string) {
  openSections.value[sec] = !openSections.value[sec];
}

const hostname = computed(() => {
  return nasState.systemTelemetry?.host?.hostname || 'nas01';
});

const defaultIp = computed(() => {
  const net = nasState.systemTelemetry?.network || [];
  const def = net.find((n) => n.isDefault);
  if (def && def.ipAddresses && def.ipAddresses.length > 0) {
    return def.ipAddresses[0].split('/')[0];
  }
  for (const n of net) {
    if (n.isUp && n.ipAddresses && n.ipAddresses.length > 0 && n.name !== 'lo') {
      return n.ipAddresses[0].split('/')[0];
    }
  }
  return '';
});

// Keydown handler for quick tree filter (Alt+F) without conflicting with CommandPalette (Ctrl+K)
function handleKeyDown(e: KeyboardEvent) {
  if (e.altKey && e.key.toLowerCase() === 'f') {
    e.preventDefault();
    searchInputRef.value?.focus();
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeyDown);
});

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeyDown);
});

// Selection handlers
function handleSelect(resourceId: string, tab: NavTab) {
  navigateTo(tab, false, resourceId);
}

function isSectionSelected(sec: string): boolean {
  if (sec === 'storage') {
    return nasState.selectedResourceId === 'node:pools' && (nasState.activeTab === 'storage-pools' || nasState.activeTab === 'zfs');
  }
  if (sec === 'vms') {
    return nasState.selectedResourceId === 'node:vms' && nasState.activeTab === 'kvm';
  }
  if (sec === 'lxc') {
    return nasState.selectedResourceId === 'node:lxc' && nasState.activeTab === 'lxc';
  }
  if (sec === 'docker') {
    return nasState.selectedResourceId === 'node:docker' && nasState.activeTab === 'docker';
  }
  if (sec === 'shares') {
    return (
      (nasState.selectedResourceId === 'node:shares' ||
        nasState.selectedResourceId === 'shares:cifs' ||
        nasState.selectedResourceId === 'shares:webdav') &&
      (nasState.activeTab === 'shares' ||
        nasState.activeTab === 'shares-cifs' ||
        nasState.activeTab === 'shares-webdav')
    );
  }
  return false;
}

function handleHeaderSelect(sec: string, resourceId: string, tab: NavTab) {
  if (isSectionSelected(sec)) {
    toggleSection(sec);
  } else {
    (openSections.value as Record<string, boolean>)[sec] = true;
    handleSelect(resourceId, tab);
  }
}

// Filter matching helpers
const query = computed(() => searchQuery.value.trim().toLowerCase());

function matches(text: string): boolean {
  if (!query.value) return true;
  return text.toLowerCase().includes(query.value);
}

const filteredPools = computed(() => {
  if (!query.value) return nasState.pools;
  return nasState.pools.filter((p) => matches(p.name) || matches(p.poolName || ''));
});

const filteredVms = computed(() => {
  if (!query.value) return nasState.vms;
  return nasState.vms.filter((v) => matches(v.name) || matches(v.vmName));
});

const filteredLxc = computed(() => {
  if (!query.value) return nasState.lxcContainers;
  return nasState.lxcContainers.filter(
    (c) => matches(c.name) || matches(c.containerName || '')
  );
});

const filteredDocker = computed(() => {
  if (!query.value) return nasState.dockerApps;
  return nasState.dockerApps.filter((a) => {
    const clean = a.appId || a.name.replace(/^dockerApps\//, '');
    return matches(clean) || matches(a.title || '') || matches(a.name);
  });
});

function isSectionVisible(section: 'storage' | 'vms' | 'lxc' | 'docker' | 'shares' | 'cron' | 'access'): boolean {
  if (!query.value) return true;
  if (section === 'storage') {
    return (
      matches('storage') ||
      matches('disks') ||
      matches('pools') ||
      matches('datasets') ||
      matches('volumes') ||
      matches('zvols') ||
      filteredPools.value.length > 0
    );
  }
  if (section === 'vms') {
    return matches('virtual machines') || matches('kvm') || matches('vms') || filteredVms.value.length > 0;
  }
  if (section === 'lxc') {
    return matches('lxc') || matches('containers') || filteredLxc.value.length > 0;
  }
  if (section === 'docker') {
    return matches('docker') || matches('apps') || filteredDocker.value.length > 0;
  }
  if (section === 'shares') {
    return matches('shares') || matches('smb') || matches('cifs') || matches('webdav');
  }
  if (section === 'cron') {
    return matches('cron') || matches('tasks') || matches('scheduled') || matches('jobs') || matches('backup');
  }
  if (section === 'access') {
    return matches('users') || matches('groups') || matches('identity') || matches('access');
  }
  return true;
}

const hasAnyVisibleSection = computed(() =>
  (['storage', 'vms', 'lxc', 'docker', 'shares', 'cron', 'access'] as const).some((s) =>
    isSectionVisible(s)
  )
);

const nodeStatusDot = computed(() => {
  const pools = nasState.pools || [];
  if (pools.some((p) => p.state && p.state !== 'ONLINE' && p.state !== 'DEGRADED')) {
    return { color: 'var(--danger)', title: 'Storage Pool Faulted / Offline' };
  }
  if (pools.some((p) => p.state === 'DEGRADED')) {
    return { color: 'var(--warning)', title: 'Node Online (Pool Degraded)' };
  }
  return { color: 'var(--success)', title: 'Node Online' };
});
</script>

<template>
  <div class="resource-tree-pane">
    <!-- Top Filter Box (Proxmox style) -->
    <div class="tree-search-bar">
      <MdiIcon :path="mdiMagnify" size="14" class="search-icon" />
      <input
        ref="searchInputRef"
        v-model="searchQuery"
        type="text"
        class="tree-search-input"
        placeholder="Filter tree (Alt+F)..."
        aria-label="Filter resource tree"
      />
      <button
        v-if="searchQuery"
        class="search-clear-btn"
        @click="searchQuery = ''"
      >
        <MdiIcon :path="mdiClose" size="13" />
      </button>
    </div>

    <!-- Tree Structure Container -->
    <div class="tree-content">
      <!-- Root Node: Server Appliance -->
      <div class="tree-node-item root-node" role="tree" aria-label="Resource Navigation Tree">
        <div
          class="tree-row"
          role="treeitem"
          tabindex="0"
          :class="{ selected: nasState.selectedResourceId === 'node:local' && nasState.activeTab === 'overview' }"
          @click="handleSelect('node:local', 'overview')"
          @keydown.enter.prevent="handleSelect('node:local', 'overview')"
          @keydown.space.prevent="handleSelect('node:local', 'overview')"
        >
          <MdiIcon :path="mdiServer" size="16" style="color: var(--text-secondary)" />
          <span class="tree-label node-name">
            {{ hostname }}
            <span v-if="defaultIp" class="tree-ip mono font-xs">({{ defaultIp }})</span>
          </span>
          <MdiIcon
            :path="mdiCircle"
            size="9"
            :style="{ color: nodeStatusDot.color, marginLeft: 'auto' }"
            :title="nodeStatusDot.title"
          />
        </div>

        <!-- Node Children -->
        <div class="tree-branch">
          <!-- 1. Storage Folder -->
          <div v-show="isSectionVisible('storage')" class="tree-group">
            <div
              class="tree-row tree-header-row"
              role="treeitem"
              tabindex="0"
              :aria-expanded="openSections.storage || Boolean(query)"
              :class="{ selected: isSectionSelected('storage') }"
              @click="handleHeaderSelect('storage', 'node:pools', 'storage-pools')"
              @keydown.enter.prevent="handleHeaderSelect('storage', 'node:pools', 'storage-pools')"
              @keydown.space.prevent="toggleSection('storage')"
            >
              <span
                class="chevron-btn"
                :title="openSections.storage || query ? 'Collapse' : 'Expand'"
                @click.stop="toggleSection('storage')"
              >
                <MdiIcon
                  :path="openSections.storage || query ? mdiChevronDown : mdiChevronRight"
                  size="14"
                  class="chevron-icon"
                />
              </span>
              <MdiIcon :path="mdiDatabase" size="15" style="color: var(--text-muted)" />
              <span class="tree-label">Storage</span>
              <span class="nav-badge font-xs">{{ nasState.pools.length }}</span>
            </div>

            <div v-show="openSections.storage || query" class="tree-sub-branch">
              <!-- Individual Storage Pools -->
              <div
                v-for="p in filteredPools"
                :key="p.name"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{ selected: nasState.selectedResourceId === `pool:${p.poolName || p.name.replace(/^zfsPools\//, '')}` }"
                @click="nasState.selectedPoolName = p.name; handleSelect(`pool:${p.poolName || p.name.replace(/^zfsPools\//, '')}`, 'storage-pools')"
                @keydown.enter.prevent="nasState.selectedPoolName = p.name; handleSelect(`pool:${p.poolName || p.name.replace(/^zfsPools\//, '')}`, 'storage-pools')"
                @keydown.space.prevent="nasState.selectedPoolName = p.name; handleSelect(`pool:${p.poolName || p.name.replace(/^zfsPools\//, '')}`, 'storage-pools')"
              >
                <MdiIcon
                  :path="mdiCircle"
                  size="7"
                  :style="{
                    color:
                      p.state === 'ONLINE'
                        ? 'var(--success-text)'
                        : p.state === 'DEGRADED'
                        ? 'var(--warning-text)'
                        : 'var(--danger-text)',
                    opacity: p.state === 'ONLINE' ? 0.75 : 0.9,
                  }"
                  :title="`Status: ${(p.state || 'ONLINE').toLowerCase()}`"
                />
                <span class="tree-label font-sm">{{ p.poolName || p.name.replace(/^zfsPools\//, '') }}</span>
              </div>

              <!-- Datasets -->
              <div
                v-if="matches('datasets') || matches('storage')"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{ selected: nasState.selectedResourceId === 'node:datasets' && nasState.activeTab === 'storage-datasets' }"
                @click="handleSelect('node:datasets', 'storage-datasets')"
                @keydown.enter.prevent="handleSelect('node:datasets', 'storage-datasets')"
                @keydown.space.prevent="handleSelect('node:datasets', 'storage-datasets')"
              >
                <MdiIcon :path="mdiDatabase" size="13" style="color: var(--text-secondary)" />
                <span class="tree-label font-sm">Datasets</span>
                <span class="nav-badge font-xs" style="margin-left: auto">
                  {{ Object.values(nasState.datasetsByPool || {}).flat().length }}
                </span>
              </div>

              <!-- Volumes (ZVols) -->
              <div
                v-if="matches('volumes') || matches('zvols') || matches('storage')"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{ selected: nasState.selectedResourceId === 'node:volumes' && nasState.activeTab === 'storage-volumes' }"
                @click="handleSelect('node:volumes', 'storage-volumes')"
                @keydown.enter.prevent="handleSelect('node:volumes', 'storage-volumes')"
                @keydown.space.prevent="handleSelect('node:volumes', 'storage-volumes')"
              >
                <MdiIcon :path="mdiLayers" size="13" style="color: var(--text-secondary)" />
                <span class="tree-label font-sm">Volumes</span>
                <span class="nav-badge font-xs" style="margin-left: auto">
                  {{ Object.values(nasState.volumesByPool || {}).flat().length }}
                </span>
              </div>

              <!-- Physical Disks -->
              <div
                v-if="matches('disks')"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{ selected: nasState.selectedResourceId === 'node:disks' && nasState.activeTab === 'storage-disks' }"
                @click="handleSelect('node:disks', 'storage-disks')"
                @keydown.enter.prevent="handleSelect('node:disks', 'storage-disks')"
                @keydown.space.prevent="handleSelect('node:disks', 'storage-disks')"
              >
                <MdiIcon :path="mdiHarddisk" size="13" style="color: var(--text-secondary)" />
                <span class="tree-label font-sm">Disks</span>
                <span class="nav-badge font-xs" style="margin-left: auto">
                  {{ nasState.disks.length }}
                </span>
              </div>

              <!-- ISOs & Images -->
              <div
                v-if="matches('iso') || matches('templates')"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{ selected: nasState.selectedResourceId === 'node:isos' }"
                @click="handleSelect('node:isos', 'kvm')"
                @keydown.enter.prevent="handleSelect('node:isos', 'kvm')"
                @keydown.space.prevent="handleSelect('node:isos', 'kvm')"
              >
                <MdiIcon :path="mdiDisc" size="13" style="color: var(--text-secondary)" />
                <span class="tree-label font-sm">ISOs & Templates</span>
              </div>
            </div>
          </div>

          <!-- 2. Virtual Machines (KVM) -->
          <div v-show="isSectionVisible('vms')" class="tree-group">
            <div
              class="tree-row tree-header-row"
              role="treeitem"
              tabindex="0"
              :aria-expanded="openSections.vms || Boolean(query)"
              :class="{ selected: isSectionSelected('vms') }"
              @click="handleHeaderSelect('vms', 'node:vms', 'kvm')"
              @keydown.enter.prevent="handleHeaderSelect('vms', 'node:vms', 'kvm')"
              @keydown.space.prevent="toggleSection('vms')"
            >
              <span
                class="chevron-btn"
                :title="openSections.vms || query ? 'Collapse' : 'Expand'"
                @click.stop="toggleSection('vms')"
              >
                <MdiIcon
                  :path="openSections.vms || query ? mdiChevronDown : mdiChevronRight"
                  size="14"
                  class="chevron-icon"
                />
              </span>
              <MdiIcon :path="mdiMonitor" size="15" style="color: var(--text-muted)" />
              <span class="tree-label">Virtual Machines</span>
              <span class="nav-badge font-xs">{{ nasState.vms.length }}</span>
            </div>

            <div v-show="openSections.vms || query" class="tree-sub-branch">
              <div
                v-if="filteredVms.length === 0"
                class="tree-empty-hint"
              >
                No VMs found
              </div>
              <div
                v-for="vm in filteredVms"
                :key="vm.name"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{
                  selected:
                    nasState.selectedResourceId === `vm:${vm.name}` ||
                    nasState.selectedResourceId === `vm:${vm.vmName}` ||
                    nasState.selectedResourceId === `vm:${vm.name.replace(/^virtualMachines\//, '')}`
                }"
                @click="handleSelect(`vm:${vm.vmName || vm.name.replace(/^virtualMachines\//, '')}`, 'kvm')"
                @keydown.enter.prevent="handleSelect(`vm:${vm.vmName || vm.name.replace(/^virtualMachines\//, '')}`, 'kvm')"
                @keydown.space.prevent="handleSelect(`vm:${vm.vmName || vm.name.replace(/^virtualMachines\//, '')}`, 'kvm')"
              >
                <img
                  v-if="getVmIcon(vm) && !failedVmIcons[vm.name]"
                  :src="getVmIcon(vm)"
                  :alt="vm.vmName"
                  class="tree-item-icon"
                  :class="{ 'is-stopped': vm.state !== 'RUNNING' }"
                  :title="`Status: ${vm.state === 'RUNNING' ? 'running' : 'stopped'}`"
                  @error="failedVmIcons[vm.name] = true"
                />
                <MdiIcon
                  v-else
                  :path="mdiMonitor"
                  size="14"
                  class="tree-item-fallback-icon"
                  :class="{ 'is-stopped': vm.state !== 'RUNNING' }"
                  :title="`Status: ${vm.state === 'RUNNING' ? 'running' : 'stopped'}`"
                />
                <span
                  class="tree-label font-sm"
                  :class="vm.state === 'RUNNING' ? 'is-running' : 'is-stopped'"
                  :title="vm.vmName"
                >
                  {{ vm.vmName }}
                </span>
                <span
                  class="tree-status-dot"
                  :class="
                    vm.state === 'RUNNING'
                      ? 'status-running'
                      : vm.state === 'PAUSED'
                      ? 'status-warning'
                      : 'status-stopped'
                  "
                  :title="`Status: ${(vm.state || 'stopped').toLowerCase()}`"
                />
              </div>
            </div>
          </div>

          <!-- 3. LXC Containers -->
          <div v-show="isSectionVisible('lxc')" class="tree-group">
            <div
              class="tree-row tree-header-row"
              role="treeitem"
              tabindex="0"
              :aria-expanded="openSections.lxc || Boolean(query)"
              :class="{ selected: isSectionSelected('lxc') }"
              @click="handleHeaderSelect('lxc', 'node:lxc', 'lxc')"
              @keydown.enter.prevent="handleHeaderSelect('lxc', 'node:lxc', 'lxc')"
              @keydown.space.prevent="toggleSection('lxc')"
            >
              <span
                class="chevron-btn"
                :title="openSections.lxc || query ? 'Collapse' : 'Expand'"
                @click.stop="toggleSection('lxc')"
              >
                <MdiIcon
                  :path="openSections.lxc || query ? mdiChevronDown : mdiChevronRight"
                  size="14"
                  class="chevron-icon"
                />
              </span>
              <MdiIcon :path="mdiCubeOutline" size="15" style="color: var(--text-muted)" />
              <span class="tree-label">LXC Containers</span>
              <span class="nav-badge font-xs">{{ nasState.lxcContainers.length }}</span>
            </div>

            <div v-show="openSections.lxc || query" class="tree-sub-branch">
              <div
                v-if="filteredLxc.length === 0"
                class="tree-empty-hint"
              >
                No LXC containers
              </div>
              <div
                v-for="c in filteredLxc"
                :key="c.name"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{
                  selected:
                    nasState.selectedResourceId === `lxc:${c.name}` ||
                    nasState.selectedResourceId === `lxc:${c.containerName}` ||
                    nasState.selectedResourceId === `lxc:${c.name.replace(/^lxcContainers\//, '')}`
                }"
                @click="handleSelect(`lxc:${c.name.replace(/^lxcContainers\//, '')}`, 'lxc')"
                @keydown.enter.prevent="handleSelect(`lxc:${c.name.replace(/^lxcContainers\//, '')}`, 'lxc')"
                @keydown.space.prevent="handleSelect(`lxc:${c.name.replace(/^lxcContainers\//, '')}`, 'lxc')"
              >
                <img
                  v-if="getLxcContainerIcon(c) && !failedLxcIcons[c.name]"
                  :src="getLxcContainerIcon(c)"
                  :alt="c.containerName || c.name"
                  class="tree-item-icon"
                  :class="{ 'is-stopped': c.state !== 'RUNNING' }"
                  :title="`Status: ${(c.state || 'stopped').toLowerCase()}`"
                  @error="failedLxcIcons[c.name] = true"
                />
                <MdiIcon
                  v-else
                  :path="mdiCubeOutline"
                  size="14"
                  class="tree-item-fallback-icon"
                  :class="{ 'is-stopped': c.state !== 'RUNNING' }"
                  :title="`Status: ${(c.state || 'stopped').toLowerCase()}`"
                />
                <span
                  class="tree-label font-sm"
                  :class="c.state === 'RUNNING' ? 'is-running' : 'is-stopped'"
                  :title="c.containerName || c.name"
                >
                  {{ c.containerName || c.name.replace('lxcContainers/', '') }}
                </span>
                <MdiIcon
                  v-if="c.state === 'FROZEN'"
                  :path="mdiSnowflake"
                  size="11"
                  style="color: var(--info-text); margin-left: auto; flex-shrink: 0"
                  title="Status: frozen"
                />
                <span
                  v-else
                  class="tree-status-dot"
                  :class="c.state === 'RUNNING' ? 'status-running' : 'status-stopped'"
                  :title="`Status: ${(c.state || 'stopped').toLowerCase()}`"
                />
              </div>
            </div>
          </div>

          <!-- 4. Docker Applications -->
          <div v-show="isSectionVisible('docker')" class="tree-group">
            <div
              class="tree-row tree-header-row"
              role="treeitem"
              tabindex="0"
              :aria-expanded="openSections.docker || Boolean(query)"
              :class="{ selected: isSectionSelected('docker') }"
              @click="handleHeaderSelect('docker', 'node:docker', 'docker')"
              @keydown.enter.prevent="handleHeaderSelect('docker', 'node:docker', 'docker')"
              @keydown.space.prevent="toggleSection('docker')"
            >
              <span
                class="chevron-btn"
                :title="openSections.docker || query ? 'Collapse' : 'Expand'"
                @click.stop="toggleSection('docker')"
              >
                <MdiIcon
                  :path="openSections.docker || query ? mdiChevronDown : mdiChevronRight"
                  size="14"
                  class="chevron-icon"
                />
              </span>
              <MdiIcon :path="mdiLayers" size="15" style="color: var(--text-muted)" />
              <span class="tree-label">Docker Apps</span>
              <span class="nav-badge font-xs">{{ nasState.dockerApps.length }}</span>
            </div>

            <div v-show="openSections.docker || query" class="tree-sub-branch">
              <div
                v-if="filteredDocker.length === 0"
                class="tree-empty-hint"
              >
                No Docker apps
              </div>
              <div
                v-for="a in filteredDocker"
                :key="a.name"
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{
                  selected:
                    nasState.selectedResourceId === `docker:${a.name}` ||
                    nasState.selectedResourceId === `docker:${a.appId}` ||
                    nasState.selectedResourceId === `docker:${a.name.replace(/^dockerApps\//, '')}`
                }"
                @click="handleSelect(`docker:${a.appId || a.name.replace(/^dockerApps\//, '')}`, 'docker')"
                @keydown.enter.prevent="handleSelect(`docker:${a.appId || a.name.replace(/^dockerApps\//, '')}`, 'docker')"
                @keydown.space.prevent="handleSelect(`docker:${a.appId || a.name.replace(/^dockerApps\//, '')}`, 'docker')"
              >
                <img
                  v-if="getDockerAppIcon(a) && !failedDockerIcons[a.name]"
                  :src="getDockerAppIcon(a)"
                  :alt="a.title || a.appId || a.name"
                  class="tree-item-icon"
                  :class="{ 'is-stopped': a.state !== 'RUNNING' }"
                  :title="`Status: ${(a.state || 'stopped').toLowerCase()}`"
                  @error="failedDockerIcons[a.name] = true"
                />
                <MdiIcon
                  v-else
                  :path="mdiDocker"
                  size="14"
                  class="tree-item-fallback-icon"
                  :class="{ 'is-stopped': a.state !== 'RUNNING' }"
                  :title="`Status: ${(a.state || 'stopped').toLowerCase()}`"
                />
                <span
                  class="tree-label font-sm"
                  :class="a.state === 'RUNNING' ? 'is-running' : 'is-stopped'"
                  :title="a.title || a.appId || a.name.replace(/^dockerApps\//, '')"
                >
                  {{ a.title || a.appId || a.name.replace(/^dockerApps\//, '') }}
                </span>
                <span
                  class="tree-status-dot"
                  :class="
                    a.state === 'RUNNING'
                      ? 'status-running'
                      : a.state === 'PARTIALLY_RUNNING'
                      ? 'status-warning'
                      : 'status-stopped'
                  "
                  :title="`Status: ${(a.state || 'stopped').toLowerCase()}`"
                />
              </div>
            </div>
          </div>

          <!-- 5. Shares -->
          <div v-show="isSectionVisible('shares')" class="tree-group">
            <div
              class="tree-row tree-header-row"
              role="treeitem"
              tabindex="0"
              :aria-expanded="openSections.shares || Boolean(query)"
              :class="{ selected: isSectionSelected('shares') }"
              @click="handleHeaderSelect('shares', 'shares:cifs', 'shares-cifs')"
              @keydown.enter.prevent="handleHeaderSelect('shares', 'shares:cifs', 'shares-cifs')"
              @keydown.space.prevent="toggleSection('shares')"
            >
              <span
                class="chevron-btn"
                :title="openSections.shares || query ? 'Collapse' : 'Expand'"
                @click.stop="toggleSection('shares')"
              >
                <MdiIcon
                  :path="openSections.shares || query ? mdiChevronDown : mdiChevronRight"
                  size="14"
                  class="chevron-icon"
                />
              </span>
              <MdiIcon :path="mdiFolderNetwork" size="15" style="color: var(--text-muted)" />
              <span class="tree-label">Shares</span>
              <span class="nav-badge font-xs">
                {{ nasState.cifsShares.length + nasState.webdavShares.length }}
              </span>
            </div>

            <div v-show="openSections.shares || query" class="tree-sub-branch">
              <div
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{
                  selected:
                    (nasState.selectedResourceId === 'shares:cifs' || nasState.selectedResourceId === 'node:shares') &&
                    (nasState.activeTab === 'shares' || nasState.activeTab === 'shares-cifs')
                }"
                @click="handleSelect('shares:cifs', 'shares-cifs')"
                @keydown.enter.prevent="handleSelect('shares:cifs', 'shares-cifs')"
                @keydown.space.prevent="handleSelect('shares:cifs', 'shares-cifs')"
              >
                <MdiIcon :path="mdiFolderNetwork" size="13" style="color: var(--text-secondary)" />
                <span class="tree-label font-sm">CIFS (SMB)</span>
                <span class="nav-badge font-xs" style="margin-left: auto">{{ nasState.cifsShares.length }}</span>
              </div>
              <div
                class="tree-row tree-leaf"
                role="treeitem"
                tabindex="0"
                :class="{ selected: nasState.selectedResourceId === 'shares:webdav' && nasState.activeTab === 'shares-webdav' }"
                @click="handleSelect('shares:webdav', 'shares-webdav')"
                @keydown.enter.prevent="handleSelect('shares:webdav', 'shares-webdav')"
                @keydown.space.prevent="handleSelect('shares:webdav', 'shares-webdav')"
              >
                <MdiIcon :path="mdiWeb" size="13" style="color: var(--text-secondary)" />
                <span class="tree-label font-sm">WebDAV</span>
                <span class="nav-badge font-xs" style="margin-left: auto">{{ nasState.webdavShares.length }}</span>
              </div>
            </div>
          </div>

          <!-- 6. Scheduled Tasks (Native CronJobs) -->
          <div v-show="isSectionVisible('cron')" class="tree-group">
            <div
              class="tree-row tree-header-row"
              role="treeitem"
              tabindex="0"
              :class="{ selected: nasState.selectedResourceId === 'node:cron' && nasState.activeTab === 'cron' }"
              @click="handleSelect('node:cron', 'cron')"
              @keydown.enter.prevent="handleSelect('node:cron', 'cron')"
              @keydown.space.prevent="handleSelect('node:cron', 'cron')"
            >
              <MdiIcon :path="mdiCalendarClock" size="15" style="color: var(--text-muted)" />
              <span class="tree-label">Scheduled Tasks</span>
              <span class="nav-badge font-xs" style="margin-left: auto">{{ nasState.cronJobs.length }}</span>
            </div>
          </div>

          <!-- 7. Access & Identity -->
          <div v-show="isSectionVisible('access')" class="tree-group">
            <div
              class="tree-row tree-header-row"
              role="treeitem"
              tabindex="0"
              :class="{ selected: nasState.selectedResourceId === 'node:identity' && nasState.activeTab === 'identity' }"
              @click="handleSelect('node:identity', 'identity')"
              @keydown.enter.prevent="handleSelect('node:identity', 'identity')"
              @keydown.space.prevent="handleSelect('node:identity', 'identity')"
            >
              <MdiIcon :path="mdiAccountGroup" size="15" style="color: var(--text-secondary)" />
              <span class="tree-label">Users & Groups</span>
              <span class="nav-badge font-xs" style="margin-left: auto">{{ nasState.users.length }}</span>
            </div>
          </div>

          <div v-if="query && !hasAnyVisibleSection" class="tree-empty-hint" style="padding: 12px 10px">
            No matching resources
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.resource-tree-pane {
  width: 260px;
  min-width: 220px;
  background: var(--sidebar-bg);
  border-right: 1px solid var(--border-subtle);
  display: flex;
  flex-direction: column;
  height: 100%;
  flex-shrink: 0;
  user-select: none;
}

.tree-search-bar {
  padding: 8px 10px;
  border-bottom: 1px solid var(--border-subtle);
  display: flex;
  align-items: center;
  position: relative;
  background: var(--sidebar-bg);
}

.search-icon {
  position: absolute;
  left: 18px;
  color: var(--text-muted);
  pointer-events: none;
}

.tree-search-input {
  width: 100%;
  background: var(--input-bg);
  border: 1px solid var(--border-default, var(--border-subtle));
  border-radius: 6px;
  padding: 5px 26px 5px 30px !important;
  font-size: 13.5px;
  color: var(--text-primary);
  outline: none;
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}

.tree-search-input:focus {
  border-color: var(--accent-primary);
}

.search-clear-btn {
  position: absolute;
  right: 16px;
  background: transparent;
  border: none;
  color: var(--text-muted);
  cursor: pointer;
  display: flex;
  align-items: center;
  padding: 2px;
}

.tree-content {
  flex: 1;
  overflow-y: auto;
  padding: 8px 6px;
}

.tree-group {
  margin-bottom: 2px;
}

.tree-group:not(:first-child) {
  margin-top: 3px;
}

.tree-row {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 5px 8px;
  border: 1px solid transparent;
  border-radius: 6px;
  cursor: pointer;
  font-size: 13.5px;
  color: var(--text-secondary);
  transition: background-color 0.14s ease, color 0.14s ease, border-color 0.14s ease;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.tree-row:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.tree-row.selected {
  background: var(--bg-hover);
  border-color: var(--border-subtle);
  color: var(--text-primary);
  font-weight: 600;
}

.tree-header-row {
  background: transparent;
  border: 1px solid transparent;
  font-weight: 600;
  font-size: 13.5px;
  color: var(--text-primary);
  padding: 5px 6px;
}

.tree-header-row .nav-badge {
  margin-left: auto;
}

.tree-header-row:hover {
  background: var(--bg-hover);
  border-color: transparent;
}

.tree-header-row.selected {
  background: var(--bg-hover);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}

.chevron-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  border-radius: 3px;
  margin-right: 1px;
  flex-shrink: 0;
  cursor: pointer;
  color: var(--text-muted);
  transition: background-color 0.12s ease, color 0.12s ease;
}

.chevron-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.tree-row.selected .chevron-btn {
  color: var(--accent-primary);
}

.chevron-icon {
  color: inherit;
}

.tree-branch {
  padding-left: 10px;
  margin-top: 2px;
}

.tree-sub-branch {
  padding-left: 14px;
  margin-top: 1px;
  border-left: 1px solid var(--border-subtle);
  margin-left: 10px;
}

.tree-leaf {
  padding: 3px 8px;
}

.tree-item-icon {
  width: 14px;
  height: 14px;
  object-fit: contain;
  flex-shrink: 0;
  border-radius: 2px;
  transition: filter 0.15s ease, opacity 0.15s ease;
}

.tree-item-fallback-icon {
  color: var(--text-secondary);
  flex-shrink: 0;
}

.tree-item-icon.is-stopped,
.tree-item-fallback-icon.is-stopped {
  filter: grayscale(100%);
  opacity: 0.35;
}

.tree-label.is-running {
  color: var(--text-primary);
  font-weight: 500;
}

.tree-row:not(.selected) .tree-label.is-stopped {
  color: var(--text-muted);
  opacity: 0.65;
}

.tree-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  margin-left: auto;
  flex-shrink: 0;
}

.tree-status-dot.status-running {
  background-color: var(--success-text);
}

.tree-status-dot.status-warning {
  background-color: var(--warning-text);
}

.tree-status-dot.status-stopped {
  background-color: transparent;
  border: 1.5px solid var(--border-strong);
  opacity: 0.7;
}

.tree-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.node-name {
  font-weight: 600;
  font-size: 13.5px;
  color: var(--text-primary);
}

.tree-ip {
  color: var(--text-muted);
  margin-left: 4px;
}

.tree-empty-hint {
  padding: 4px 8px;
  font-size: 12px;
  color: var(--text-muted);
  font-style: italic;
}

.font-sm {
  font-size: 13.5px;
}

.font-xs {
  font-size: 12px;
}
</style>
