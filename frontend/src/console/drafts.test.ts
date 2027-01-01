import { act, renderHook } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { setLeavePrompt, useDraft } from './drafts';

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

// Chrome reports two quick Backs as two events, both before the move that
// undoes the first one has run. jsdom does not, so the events are played here.
it('undoes several quick Backs together and asks once', () => {
  vi.useFakeTimers();
  const go = vi.spyOn(history, 'go').mockImplementation(() => undefined);
  const arrive = (idx: number, url: string) => {
    history.replaceState({ idx }, '', url);
    window.dispatchEvent(new PopStateEvent('popstate', { state: { idx } }));
  };
  const ask = vi.fn();
  const release = setLeavePrompt(ask);
  history.replaceState({ idx: 3 }, '', '/config');
  const draft = renderHook(() => useDraft());
  act(() => {
    draft.result.current.mark();
  });

  arrive(2, '/nodes');
  arrive(1, '/');
  vi.runAllTimers();
  expect(go.mock.calls).toEqual([[2]]);
  expect(ask).not.toHaveBeenCalled();

  arrive(3, '/config');
  vi.runAllTimers();
  expect(go).toHaveBeenCalledTimes(1);
  expect(ask).toHaveBeenCalledTimes(1);
  const proceed = ask.mock.calls[0]?.[0] as () => void;
  proceed();
  expect(go).toHaveBeenLastCalledWith(-1);
  draft.unmount();
  release();
});
