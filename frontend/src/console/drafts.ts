// Unsaved console forms. Leaving one asks through the panel's own dialog, so the
// question is asynchronous: callers pass what to do once the draft may go.
// Forms from outside the console keep their own guard in shared/drafts, which is
// consulted after this one.
import { useEffect, useRef } from 'react';
import { allowNavigation } from '@/shared/drafts';

type Proceed = () => void;
const dirty = new Set<symbol>();
let ask: ((proceed: Proceed) => void) | null = null;

/** The console registers its dialog here; without one a draft is never dropped. */
export function setLeavePrompt(prompt: (proceed: Proceed) => void) {
  ask = prompt;
  return () => {
    if (ask === prompt) ask = null;
  };
}

/** Runs proceed now, or after the user agreed to drop every unsaved console form. */
export function leaveThen(proceed: Proceed) {
  const go = () => {
    if (allowNavigation()) proceed();
  };
  if (!dirty.size) go();
  else
    ask?.(() => {
      dirty.clear();
      go();
    });
}

export function useDraft(active = false) {
  const id = useRef(Symbol('draft'));
  useEffect(() => {
    const key = id.current;
    if (active) dirty.add(key);
    return () => {
      dirty.delete(key);
    };
  }, [active]);
  return {
    mark: () => {
      dirty.add(id.current);
    },
    clear: () => {
      dirty.delete(id.current);
    },
    /** Like leaveThen, for closing this one form. */
    leave: (proceed: Proceed) => {
      const drop = () => {
        dirty.delete(id.current);
        proceed();
      };
      if (!dirty.has(id.current)) drop();
      else ask?.(drop);
    },
  };
}

/** Holds back browser navigation and tab closing while a console form is unsaved. */
export function useGuardConsoleDrafts() {
  useEffect(() => {
    let url = location.href;
    function check(e: Event) {
      if (location.href === url) return;
      if (!dirty.size) {
        url = location.href;
        return;
      }
      const target = location.href;
      e.stopImmediatePropagation();
      history.replaceState(history.state, '', url);
      ask?.(() => {
        dirty.clear();
        history.pushState(history.state, '', target);
        window.dispatchEvent(new PopStateEvent('popstate'));
      });
    }
    // The browser draws this one itself; a page cannot replace it on tab close.
    function unload(e: BeforeUnloadEvent) {
      if (dirty.size) e.preventDefault();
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
