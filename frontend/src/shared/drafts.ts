import { useEffect, useRef } from 'react';

export const validId = (id: string) => /^[a-z0-9][a-z0-9-]{0,62}$/.test(id);
export const idHint = (fa: boolean) =>
  fa ? 'حروف کوچک انگلیسی، عدد و خط تیره، مانند iran-01' : 'Use a–z, 0–9 and hyphens, e.g. iran-01';
export const newMask = () =>
  Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');

export function requestKey() {
  let payload = '',
    key = '';
  return (body: unknown) => {
    const next = JSON.stringify(body);
    if (payload !== next) {
      key = crypto.randomUUID();
      payload = next;
    }
    return key;
  };
}

const dirty = new Set<symbol>();
const confirmLeave = () =>
  window.confirm(
    document.documentElement.lang === 'fa'
      ? 'تغییرات ذخیره نشده را دور می‌اندازید؟'
      : 'Discard unsaved changes?',
  );
export function allowNavigation() {
  if (!dirty.size) return true;
  if (!confirmLeave()) return false;
  dirty.clear();
  return true;
}

export function useDraft(active = false) {
  const id = useRef(Symbol('draft'));
  const mark = () => {
    dirty.add(id.current);
  };
  const clear = () => {
    dirty.delete(id.current);
  };
  const leave = () => {
    if (dirty.has(id.current) && !confirmLeave()) return false;
    clear();
    return true;
  };
  useEffect(() => {
    const key = id.current;
    if (active) dirty.add(key);
    return () => {
      dirty.delete(key);
    };
  }, [active]);
  return { mark, clear, leave };
}

export function useGuardNavigation() {
  useEffect(() => {
    let url = location.href;
    function check(e: Event) {
      if (location.href === url) return;
      if (!allowNavigation()) {
        e.stopImmediatePropagation();
        history.replaceState(history.state, '', url);
      } else url = location.href;
    }
    function unload(e: BeforeUnloadEvent) {
      if (!dirty.size) return;
      e.preventDefault();
    }
    function sync() {
      url = location.href;
    }
    window.addEventListener('beforeunload', unload);
    window.addEventListener('popstate', check, true);
    window.addEventListener('hashchange', check, true);
    window.addEventListener('marmot:navigate', sync);
    return () => {
      window.removeEventListener('beforeunload', unload);
      window.removeEventListener('popstate', check, true);
      window.removeEventListener('hashchange', check, true);
      window.removeEventListener('marmot:navigate', sync);
    };
  }, []);
}
