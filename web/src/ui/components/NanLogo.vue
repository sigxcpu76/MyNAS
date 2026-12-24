<script setup lang="ts">
withDefaults(
  defineProps<{
    size?: number;
    showText?: boolean;
    subtitle?: string;
  }>(),
  {
    size: 36,
    showText: true,
    subtitle: 'Not Another NAS',
  }
);
</script>

<template>
  <div class="nan-brand-wrapper">
    <svg
      :width="size"
      :height="size"
      viewBox="0 0 64 64"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      class="nan-logo-svg"
    >
      <!-- Squircle Chassis Base -->
      <rect
        x="2"
        y="2"
        width="60"
        height="60"
        rx="13"
        fill="var(--bg-surface, #1b1e23)"
        stroke="var(--border-strong, #434b57)"
        stroke-width="2"
      />

      <!-- Server Drive Bays -->
      <g transform="translate(8, 9)">
        <!-- Drive 1 -->
        <rect x="0" y="0" width="48" height="9" rx="2.5" fill="var(--bg-elevated, #22262d)" stroke="var(--border-subtle, #262a31)" stroke-width="1" />
        <circle cx="5.5" cy="4.5" r="1.5" fill="var(--text-secondary, #b4bcc8)" />
        <circle cx="10.5" cy="4.5" r="1.1" fill="var(--text-muted, #848e9c)" />
        <line x1="16" y1="4.5" x2="43" y2="4.5" stroke="var(--text-muted, #848e9c)" stroke-width="1.2" stroke-linecap="round" stroke-dasharray="2 3" opacity="0.65" />

        <!-- Drive 2 -->
        <rect x="0" y="12" width="48" height="9" rx="2.5" fill="var(--bg-elevated, #22262d)" stroke="var(--border-subtle, #262a31)" stroke-width="1" />
        <circle cx="5.5" cy="16.5" r="1.5" fill="var(--text-secondary, #b4bcc8)" />
        <circle cx="10.5" cy="16.5" r="1.1" fill="var(--text-muted, #848e9c)" />
        <line x1="16" y1="16.5" x2="43" y2="16.5" stroke="var(--text-muted, #848e9c)" stroke-width="1.2" stroke-linecap="round" stroke-dasharray="2 3" opacity="0.65" />

        <!-- Drive 3 -->
        <rect x="0" y="24" width="48" height="9" rx="2.5" fill="var(--bg-elevated, #22262d)" stroke="var(--border-subtle, #262a31)" stroke-width="1" />
        <circle cx="5.5" cy="28.5" r="1.5" fill="var(--text-secondary, #b4bcc8)" />
        <circle cx="10.5" cy="28.5" r="1.1" fill="var(--text-muted, #848e9c)" />
        <line x1="16" y1="28.5" x2="43" y2="28.5" stroke="var(--text-muted, #848e9c)" stroke-width="1.2" stroke-linecap="round" stroke-dasharray="2 3" opacity="0.65" />
      </g>

      <!-- NaN Badge Baseplate -->
      <rect x="12" y="44" width="40" height="14" rx="4" fill="var(--bg-elevated, #22262d)" stroke="var(--border-default, #313741)" stroke-width="1" />
      <text x="32" y="54.2" fill="var(--text-primary, #eef1f5)" font-family="Inter, system-ui, -apple-system, sans-serif" font-size="9.5" font-weight="700" text-anchor="middle" letter-spacing="0.8">NaN</text>
    </svg>

    <div v-if="showText" class="nan-text-group">
      <div class="nan-title">
        <span class="nan-title-main">NaN</span>
      </div>
      <div class="nan-subtitle">{{ subtitle }}</div>
    </div>
  </div>
</template>

<style scoped>
.nan-brand-wrapper {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  user-select: none;
}

.nan-logo-svg {
  flex-shrink: 0;
}

.nan-text-group {
  display: flex;
  flex-direction: column;
}

.nan-title {
  display: flex;
  align-items: baseline;
  gap: 6px;
  line-height: 1.1;
}

.nan-title-main {
  font-size: 16px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--text-primary);
}

.nan-subtitle {
  font-size: 11px;
  font-weight: 500;
  color: var(--text-muted);
  letter-spacing: 0.01em;
  margin-top: 1px;
}
</style>
