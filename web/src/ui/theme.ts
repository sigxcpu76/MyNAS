/**
 * Theme Management Module for NaN (Not Another NAS)
 *
 * Provides 5 Dark and 4 Light themes with verified WCAG AA/AAA contrast ratios:
 *
 * Dark:
 * - Clean Dark (Default: neutral corporate graphite, zero neon/purple glow)
 * - Tokyo Night (Signature dark blue/navy & vibrant cyan/purple accents)
 * - Catppuccin Mocha (Soothing dark palette)
 * - GitHub Dark (Developer standard high-contrast dark)
 * - Graphite (Muted neutral dark palette with low-saturation accents)
 *
 * Light:
 * - Clean Light (Crisp off-white canvas, pure white cards, navy accent)
 * - GitHub Light (High contrast clean white, contrast >= 5.1:1 on all text)
 * - Catppuccin Latte (Warm daylight palette with deep text contrast >= 5.0:1)
 * - One Light (Deep contrast Atom editor style, contrast >= 5.1:1)
 */

import { computed, ref } from 'vue';

export type ThemeMode = 'dark' | 'light';

export type ThemeId =
  | 'clean-dark'
  | 'tokyo-night'
  | 'catppuccin-mocha'
  | 'github-dark'
  | 'graphite'
  | 'clean-light'
  | 'github-light'
  | 'catppuccin-latte'
  | 'one-light';

export interface ThemeDefinition {
  id: ThemeId;
  name: string;
  mode: ThemeMode;
  description: string;
  preview: {
    bg: string;
    surface: string;
    accent: string;
    text: string;
  };
}

export const THEMES: readonly ThemeDefinition[] = [
  // 5 Dark Themes
  {
    id: 'clean-dark',
    name: 'Clean Dark',
    mode: 'dark',
    description: 'Neutral corporate graphite with crisp blue accents and zero neon glow',
    preview: {
      bg: '#111316',
      surface: '#1b1e23',
      accent: '#3b82f6',
      text: '#eef1f5',
    },
  },
  {
    id: 'tokyo-night',
    name: 'Tokyo Night',
    mode: 'dark',
    description: 'Clean dark blue-navy aesthetic with vibrant Tokyo neon highlights',
    preview: {
      bg: '#1a1b26',
      surface: '#1f2335',
      accent: '#7aa2f7',
      text: '#c0caf5',
    },
  },
  {
    id: 'catppuccin-mocha',
    name: 'Catppuccin Mocha',
    mode: 'dark',
    description: 'Soothing pastel dark theme with rich charcoal background',
    preview: {
      bg: '#1e1e2e',
      surface: '#181825',
      accent: '#89b4fa',
      text: '#cdd6f4',
    },
  },
  {
    id: 'github-dark',
    name: 'GitHub Dark',
    mode: 'dark',
    description: 'High-clarity standard dark theme used across GitHub ecosystem',
    preview: {
      bg: '#0d1117',
      surface: '#161b22',
      accent: '#58a6ff',
      text: '#f0f6fc',
    },
  },
  {
    id: 'graphite',
    name: 'Graphite',
    mode: 'dark',
    description: 'Restrained matte charcoal theme with muted, low-saturation accents',
    preview: {
      bg: '#141518',
      surface: '#1a1c20',
      accent: '#8397ad',
      text: '#d8dbe0',
    },
  },

  // 4 Light Themes (High Contrast)
  {
    id: 'clean-light',
    name: 'Clean Light',
    mode: 'light',
    description: 'Crisp off-white canvas, pure white cards, and high-contrast navy accents',
    preview: {
      bg: '#f4f6f9',
      surface: '#ffffff',
      accent: '#1d4ed8',
      text: '#111827',
    },
  },
  {
    id: 'github-light',
    name: 'GitHub Light',
    mode: 'light',
    description: 'Clean white and slate theme with high contrast typography (WCAG AAA)',
    preview: {
      bg: '#f6f8fa',
      surface: '#ffffff',
      accent: '#0969da',
      text: '#1f2328',
    },
  },
  {
    id: 'catppuccin-latte',
    name: 'Catppuccin Latte',
    mode: 'light',
    description: 'Warm modern daylight theme with crisp charcoal text contrast',
    preview: {
      bg: '#eff1f5',
      surface: '#ffffff',
      accent: '#185adb',
      text: '#4c4f69',
    },
  },
  {
    id: 'one-light',
    name: 'One Light',
    mode: 'light',
    description: 'Classic Atom One light theme with deep contrast text and icons',
    preview: {
      bg: '#fafafa',
      surface: '#ffffff',
      accent: '#0172a3',
      text: '#24292e',
    },
  },
] as const;

export const DEFAULT_THEME_ID: ThemeId = 'clean-dark';
export const THEME_STORAGE_KEY = 'nan_theme_v1';
export const LEGACY_THEME_STORAGE_KEY = 'aegis_nas_theme_v1';

export const activeThemeId = ref<ThemeId>(DEFAULT_THEME_ID);

export const activeTheme = computed<ThemeDefinition>(() => {
  return THEMES.find((t) => t.id === activeThemeId.value) || THEMES[0];
});

export const isDarkMode = computed<boolean>(() => activeTheme.value.mode === 'dark');

export const darkThemes = computed<ThemeDefinition[]>(() =>
  THEMES.filter((t) => t.mode === 'dark')
);

export const lightThemes = computed<ThemeDefinition[]>(() =>
  THEMES.filter((t) => t.mode === 'light')
);

export function applyTheme(themeId: ThemeId): void {
  const theme = THEMES.find((t) => t.id === themeId) || THEMES[0];
  activeThemeId.value = theme.id;

  if (typeof document !== 'undefined') {
    const el = document.documentElement;
    el.setAttribute('data-theme', theme.id);
    el.setAttribute('data-mode', theme.mode);
    el.classList.toggle('dark', theme.mode === 'dark');
    const metaTheme = document.querySelector('meta[name="theme-color"]');
    if (metaTheme) {
      metaTheme.setAttribute('content', theme.preview.bg);
    }
  }

  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      window.localStorage.setItem(THEME_STORAGE_KEY, theme.id);
    }
  } catch {
    // Ignore localStorage issues
  }
}

export function initTheme(): void {
  let initialTheme: ThemeId = DEFAULT_THEME_ID;
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      const stored =
        window.localStorage.getItem(THEME_STORAGE_KEY) ||
        window.localStorage.getItem(LEGACY_THEME_STORAGE_KEY);
      if (stored && THEMES.some((t) => t.id === stored)) {
        initialTheme = stored as ThemeId;
      }
    }
  } catch {
    // Ignore
  }
  applyTheme(initialTheme);
}
