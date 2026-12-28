import { useContext, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { PageActionsContext } from './pageActions';

/** A page's main action: in the header slot when there is one, else in place. */
export function PageAction({ children }: { children: ReactNode }) {
  const slot = useContext(PageActionsContext);
  return slot ? createPortal(children, slot) : <div className="mb-4 flex justify-end">{children}</div>;
}
