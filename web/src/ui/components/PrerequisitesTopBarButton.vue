<script setup lang="ts">
import { computed } from 'vue';
import {
  mdiShieldAlert,
  mdiShieldCheck,
  mdiShieldRemove,
} from '@mdi/js';
import MdiIcon from './MdiIcon.vue';
import { nasState } from '../store';

const emit = defineEmits<{
  (e: 'click'): void;
}>();

const installedCount = computed(() => {
  return nasState.prerequisites.filter((p) => p.status === 'INSTALLED').length;
});

const missingList = computed(() => {
  return nasState.prerequisites.filter((p) => p.status !== 'INSTALLED');
});

const missingCount = computed(() => missingList.value.length);

const isStorageMissing = computed(() => {
  return missingList.value.some(
    (p) => p.category === 'STORAGE' || p.name.includes('zfs') || p.name.includes('zpool')
  );
});

const statusLevel = computed<'green' | 'amber' | 'red'>(() => {
  if (nasState.prerequisites.length === 0) {
    return nasState.initialLoaded ? 'red' : 'amber';
  }
  if (missingCount.value === 0 && installedCount.value > 0) {
    return 'green';
  }
  if (isStorageMissing.value || installedCount.value === 0) {
    return 'red';
  }
  return 'amber';
});

const tooltipText = computed(() => {
  if (statusLevel.value === 'green') {
    return `System Prerequisites: All ${installedCount.value} components verified & compliant. Click to view.`;
  }
  if (statusLevel.value === 'amber') {
    return `System Prerequisites: ${missingCount.value} missing (Click to view instructions to fix).`;
  }
  return `System Prerequisites: ${missingCount.value} missing (Critical Storage/System required! Click to fix).`;
});
</script>

<template>
  <button
    class="prereq-topbar-btn"
    :class="`btn-${statusLevel}`"
    :title="tooltipText"
    aria-label="System Prerequisites Status"
    @click="emit('click')"
  >
    <span class="indicator-icon">
      <MdiIcon
        :path="statusLevel === 'green' ? mdiShieldCheck : statusLevel === 'amber' ? mdiShieldAlert : mdiShieldRemove"
        size="16"
      />
    </span>

    <span class="status-pill sr-only" :class="`pill-${statusLevel}`">
      {{ statusLevel === 'green' ? 'OK' : `${missingCount} Missing` }}
    </span>
  </button>
</template>

<style scoped>
.prereq-topbar-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border-radius: 6px;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
  user-select: none;
  border: 1px solid var(--border-subtle);
}

.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}

.prereq-topbar-btn:hover {
  background: var(--bg-hover);
  border-color: var(--border-strong);
  color: var(--text-primary);
}

/* Green Status — quiet neutral chrome when healthy */
.btn-green {
  background: var(--bg-surface);
  border-color: var(--border-subtle);
  color: var(--text-secondary);
}
.btn-green .indicator-icon {
  color: inherit;
}
.pill-green {
  background: var(--success-bg);
  color: var(--success-text);
}

/* Amber Status */
.btn-amber {
  background: var(--warning-bg, rgba(224, 175, 104, 0.15));
  border-color: var(--warning-border, rgba(224, 175, 104, 0.35));
  color: var(--text-primary);
}
.btn-amber .indicator-icon {
  color: var(--warning-text, #e0af68);
}
.pill-amber {
  background: rgba(224, 175, 104, 0.25);
  color: var(--warning-text, #e0af68);
}

/* Red Status */
.btn-red {
  background: var(--danger-bg, rgba(247, 118, 142, 0.15));
  border-color: var(--danger-border, rgba(247, 118, 142, 0.35));
  color: var(--text-primary);
}
.btn-red .indicator-icon {
  color: var(--danger-text, #f7768e);
}
.pill-red {
  background: rgba(247, 118, 142, 0.25);
  color: var(--danger-text, #f7768e);
}

.indicator-icon {
  display: flex;
  align-items: center;
  justify-content: center;
}

.btn-text {
  font-size: 12px;
  font-weight: 600;
}

.status-pill {
  font-size: 11px;
  padding: 1px 6px;
  border-radius: 10px;
  font-weight: 700;
  font-family: var(--font-mono, monospace);
}

@media (max-width: 768px) {
  .btn-text {
    display: none;
  }
}
</style>
