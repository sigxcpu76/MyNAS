import { computed } from 'vue';
import { activeThemeId, isDarkMode } from '../theme';

export function useChartPalette() {
  return computed(() => {
    if (activeThemeId.value === 'clean-dark') {
      return {
        textColor: '#eef1f5',
        subtextColor: '#848e9c',
        borderColor: '#262a31',
        tooltipBg: '#1b1e23',
        tooltipBorder: '#313741',

        // ZFS Pool Usage
        allocated: '#3b82f6',
        free: '#262a31',

        // ZFS Pool Frag
        fragHigh: '#ef4444',
        fragMed: '#f59e0b',
        fragLow: '#3b82f6',
        contiguous: '#10b981',

        // RAM Slices (zero neon purple)
        ramServices: '#3b82f6',
        ramArc: '#64748b',
        ramBuffers: '#f59e0b',
        ramFree: '#10b981',

        // CPU Gauge
        cpuLow: '#10b981',
        cpuMed: '#f59e0b',
        cpuHigh: '#ef4444',
        gaugeBg: '#262a31',

        // Network Traffic Graph
        netIn: '#10b981',
        netInArea: 'rgba(16, 185, 129, 0.14)',
        netOut: '#3b82f6',
        netOutArea: 'rgba(59, 130, 246, 0.14)',
        gridBorder: 'rgba(255, 255, 255, 0.06)',
      };
    }

    if (activeThemeId.value === 'clean-light') {
      return {
        textColor: '#111827',
        subtextColor: '#667085',
        borderColor: '#e4e8ef',
        tooltipBg: '#ffffff',
        tooltipBorder: '#d6dce6',

        // ZFS Pool Usage
        allocated: '#1d4ed8',
        free: '#e4e8ef',

        // ZFS Pool Frag
        fragHigh: '#b91c1c',
        fragMed: '#b45309',
        fragLow: '#1d4ed8',
        contiguous: '#15803d',

        // RAM Slices (zero neon purple)
        ramServices: '#1d4ed8',
        ramArc: '#475569',
        ramBuffers: '#b45309',
        ramFree: '#15803d',

        // CPU Gauge
        cpuLow: '#15803d',
        cpuMed: '#b45309',
        cpuHigh: '#b91c1c',
        gaugeBg: '#e4e8ef',

        // Network Traffic Graph
        netIn: '#15803d',
        netInArea: 'rgba(21, 128, 61, 0.12)',
        netOut: '#1d4ed8',
        netOutArea: 'rgba(29, 78, 216, 0.12)',
        gridBorder: 'rgba(16, 24, 40, 0.07)',
      };
    }

    if (activeThemeId.value === 'graphite') {
      return {
        textColor: '#d8dbe0',
        subtextColor: '#9ea4ae',
        borderColor: '#262930',
        tooltipBg: '#1a1c20',
        tooltipBorder: '#383d47',

        // ZFS Pool Usage
        allocated: '#8397ad',
        free: '#2a2e35',

        // ZFS Pool Frag
        fragHigh: '#c27c7c',
        fragMed: '#bfa270',
        fragLow: '#7fa1b5',
        contiguous: '#7ea384',

        // RAM Slices
        ramServices: '#8397ad',
        ramArc: '#9c8fa6',
        ramBuffers: '#bfa270',
        ramFree: '#7ea384',

        // CPU Gauge
        cpuLow: '#7ea384',
        cpuMed: '#bfa270',
        cpuHigh: '#c27c7c',
        gaugeBg: '#2a2e35',

        // Network Traffic Graph
        netIn: '#7ea384',
        netInArea: 'rgba(126, 163, 132, 0.18)',
        netOut: '#8397ad',
        netOutArea: 'rgba(131, 151, 173, 0.18)',
        gridBorder: 'rgba(255, 255, 255, 0.06)',
      };
    }

    const dark = isDarkMode.value;
    return {
      textColor: dark ? '#c0caf5' : '#1f2328',
      subtextColor: dark ? '#a9b1d6' : '#57606a',
      borderColor: dark ? '#24283b' : '#d0d7de',
      tooltipBg: dark ? '#1f2335' : '#ffffff',
      tooltipBorder: dark ? '#3b4261' : '#d0d7de',

      // ZFS Pool Usage
      allocated: dark ? '#7aa2f7' : '#0969da',
      free: dark ? '#292e42' : '#eaeef2',

      // ZFS Pool Frag
      fragHigh: dark ? '#f7768e' : '#cf222e',
      fragMed: dark ? '#e0af68' : '#bf8700',
      fragLow: dark ? '#7dcfff' : '#0969da',
      contiguous: dark ? '#9ece6a' : '#1a7f37',

      // RAM Slices
      ramServices: dark ? '#7aa2f7' : '#0969da',
      ramArc: dark ? '#bb9af7' : '#8250df',
      ramBuffers: dark ? '#e0af68' : '#9a6700',
      ramFree: dark ? '#9ece6a' : '#1a7f37',

      // CPU Gauge
      cpuLow: dark ? '#9ece6a' : '#1a7f37',
      cpuMed: dark ? '#e0af68' : '#bf8700',
      cpuHigh: dark ? '#f7768e' : '#cf222e',
      gaugeBg: dark ? '#292e42' : '#eaeef2',

      // Network Traffic Graph
      netIn: dark ? '#9ece6a' : '#1a7f37',
      netInArea: dark ? 'rgba(158, 206, 106, 0.22)' : 'rgba(26, 127, 55, 0.16)',
      netOut: dark ? '#7aa2f7' : '#0969da',
      netOutArea: dark ? 'rgba(122, 162, 247, 0.22)' : 'rgba(9, 105, 218, 0.16)',
      gridBorder: dark ? 'rgba(255, 255, 255, 0.08)' : 'rgba(0, 0, 0, 0.08)',
    };
  });
}
