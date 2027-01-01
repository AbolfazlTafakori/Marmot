// Unsaved console forms. Leaving one asks through the panel's own dialog, so the
// question is asynchronous: callers pass what to do once the draft may go.
// Forms from outside the console keep their own guard in shared/drafts, which is
// consulted after this one.
import { useEffect, useRef } from 'react';
import { allowNavigation } from '@/shared/drafts';

type Proceed = () => void;
const dirty = new Set<symbol>();
let ask: ((proceed: Proceed) => void) | null = null;

// Where the user was when the first form became unsaved. The router numbers its
// history entries, so a refused move can be undone without rewriting history.
let here = { url: '', state: null as unknown };
// A refusal in progress: where the user wanted to go, until the browser is back.
let refused: { delta: number; timer: number } | null = null;
// Moves that follow each other closely are refused as one.
const settle = 40;
const position = (state: unknown) => (state as { idx?: number } | null)?.idx;

function hold(key: symbol) {
  if (!dirty.size) here = { url: location.href, state: history.state };
  dirty.add(key);
}

function offset() {
  const from = position(here.state);
  const to = position(history.state);
  return from === undefined || to === undefined ? undefined : to - from;
}

function onPopState(e: PopStateEvent) {
  if (!refused && (!dirty.size || location.href === here.url)) return;
  e.stopImmediatePropagation();
  const delta = offset();
  if (delta === undefined) {
    // Not an entry of the router: put ours on top again.
    history.pushState(here.state, '', here.url);
    askToGo(-1);
    return;
  }
  // Back pressed twice, or the way back itself, arrive as further events. Each
  // one says where the browser is now, so wait for the last and go from there.
  const wanted = refused?.delta ?? delta;
  clearTimeout(refused?.timer);
  refused = {
    delta: wanted,
    timer: window.setTimeout(() => {
      const now = offset();
      if (now) {
        history.go(-now);
        return;
      }
      refused = null;
      askToGo(wanted);
    }, settle),
  };
}

function askToGo(delta: number) {
  ask?.(() => {
    dirty.clear();
    history.go(delta);
  });
}

// The browser draws this one itself; a page cannot replace it on tab close.
function onBeforeUnload(e: BeforeUnloadEvent) {
  if (dirty.size) e.preventDefault();
}

// Added when this module loads, before the router mounts: popstate listeners on
// window run in the order they were added, and the router must not hear a move
// that is being refused.
window.addEventListener('popstate', onPopState, true);
window.addEventListener('beforeunload', onBeforeUnload);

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
    if (active) hold(key);
    return () => {
      dirty.delete(key);
    };
  }, [active]);
  return {
    mark: () => {
      hold(id.current);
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
