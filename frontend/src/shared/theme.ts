import { useSyncExternalStore } from 'react';
import { readPref, writePref } from './prefs';

export type ThemeChoice = 'system' | 'light' | 'dark';

let choice: ThemeChoice = initial();
const listeners = new Set<() => void>();

function initial(): ThemeChoice {
  const v = readPref('theme');
  if (v === 'light' || v === 'dark' || v === 'system') return v;
  return 'dark';
}

function systemDark(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-color-scheme: dark)').matches
  );
}

export function isThemeDark(c: ThemeChoice = choice): boolean {
  return c === 'dark' || (c === 'system' && systemDark());
}

function apply(): void {
  if (typeof document === 'undefined') return;
  document.documentElement.dataset.theme = isThemeDark() ? 'dark' : 'light';
}

apply();

if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    if (choice === 'system') {
      apply();
      listeners.forEach((l) => {
        l();
      });
    }
  });
}

export function setTheme(c: ThemeChoice): void {
  choice = c;
  writePref('theme', c);
  apply();
  listeners.forEach((l) => {
    l();
  });
}

function subscribe(l: () => void): () => void {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function useTheme(): [ThemeChoice, (c: ThemeChoice) => void] {
  return [useSyncExternalStore(subscribe, () => choice), setTheme];
}
