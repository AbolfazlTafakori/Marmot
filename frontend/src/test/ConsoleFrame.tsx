import { useState, type ReactNode } from 'react';
import { PageActionsContext } from '@/shared/ui';

/** The parts of the console's page frame that older pages are placed in. */
export function ConsoleFrame({ children }: { children: ReactNode }) {
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  return (
    <PageActionsContext.Provider value={slot}>
      <main>
        <div className="heading">
          <h1 tabIndex={-1}>console title</h1>
          <div className="actions" data-testid="page-actions" ref={setSlot} />
        </div>
        {children}
      </main>
    </PageActionsContext.Provider>
  );
}
