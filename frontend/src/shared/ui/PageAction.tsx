import { useLayoutEffect, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';

/**
 * Puts a page's main action in the console's header row, at its inline end,
 * next to the title the console already prints. Outside the console frame the
 * action stays where it is written.
 */
export function PageAction({ children }: { children: ReactNode }) {
  const [slot, setSlot] = useState<Element | null>();
  useLayoutEffect(() => {
    setSlot(document.querySelector('main > .heading > .actions'));
  }, []);
  if (slot === undefined) return null;
  return slot ? createPortal(children, slot) : <div className="mb-4 flex justify-end">{children}</div>;
}
