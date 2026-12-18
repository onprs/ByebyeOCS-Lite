import React, { createContext, useContext, useEffect, useState } from 'react';

export type ColorScheme = 'graphite' | 'grove' | 'indigo';
export type ThemeMode = 'system' | 'light' | 'dark';

interface AppearanceContextValue {
  scheme: ColorScheme;
  mode: ThemeMode;
  resolvedTheme: 'light' | 'dark';
  setScheme: (scheme: ColorScheme) => void;
  setMode: (mode: ThemeMode) => void;
}

const STORAGE_SCHEME_KEY = 'byebyeocs_lite_scheme';
const STORAGE_MODE_KEY = 'byebyeocs_lite_mode';

const AppearanceContext = createContext<AppearanceContextValue | null>(null);

function detectSystemTheme(): 'light' | 'dark' {
  if (typeof window === 'undefined' || !window.matchMedia) return 'light';
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

export function AppearanceProvider({ children }: { children: React.ReactNode }) {
  const [scheme, setSchemeState] = useState<ColorScheme>(() => {
    const saved = localStorage.getItem(STORAGE_SCHEME_KEY);
    if (saved === 'graphite' || saved === 'grove' || saved === 'indigo') return saved;
    return 'graphite';
  });
  const [mode, setModeState] = useState<ThemeMode>(() => {
    const saved = localStorage.getItem(STORAGE_MODE_KEY);
    if (saved === 'system' || saved === 'light' || saved === 'dark') return saved;
    return 'system';
  });
  const [systemTheme, setSystemTheme] = useState<'light' | 'dark'>(detectSystemTheme);

  useEffect(() => {
    const media = window.matchMedia('(prefers-color-scheme: dark)');
    const listener = (e: MediaQueryListEvent) => setSystemTheme(e.matches ? 'dark' : 'light');
    media.addEventListener('change', listener);
    return () => media.removeEventListener('change', listener);
  }, []);

  const resolvedTheme = mode === 'system' ? systemTheme : mode;

  useEffect(() => {
    const root = document.documentElement;
    if (scheme === 'graphite') {
      root.removeAttribute('data-color-scheme');
    } else {
      root.setAttribute('data-color-scheme', scheme);
    }
    if (resolvedTheme === 'dark') {
      root.setAttribute('data-theme', 'dark');
    } else {
      root.removeAttribute('data-theme');
    }
  }, [scheme, resolvedTheme]);

  const setScheme = (next: ColorScheme) => {
    setSchemeState(next);
    localStorage.setItem(STORAGE_SCHEME_KEY, next);
  };

  const setMode = (next: ThemeMode) => {
    setModeState(next);
    localStorage.setItem(STORAGE_MODE_KEY, next);
  };

  return (
    <AppearanceContext.Provider value={{ scheme, mode, resolvedTheme, setScheme, setMode }}>
      {children}
    </AppearanceContext.Provider>
  );
}

export function useAppearance(): AppearanceContextValue {
  const ctx = useContext(AppearanceContext);
  if (!ctx) throw new Error('useAppearance must be used within AppearanceProvider');
  return ctx;
}
