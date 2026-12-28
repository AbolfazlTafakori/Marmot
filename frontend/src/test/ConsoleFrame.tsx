import type { ReactNode } from 'react';

/** The parts of the console's page frame that older pages are placed in. */
export function ConsoleFrame({ children }: { children: ReactNode }) {
  return (
    <main>
      <div className="heading">
        <h1 tabIndex={-1}>console title</h1>
        <div className="actions" data-testid="page-actions" />
      </div>
      {children}
    </main>
  );
}
