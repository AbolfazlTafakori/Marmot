import { render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { PageActionsContext } from '@/shared/ui';
import { PageAction } from './PageAction';

function Frame() {
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  return (
    <PageActionsContext.Provider value={slot}>
      <div data-testid="slot" ref={setSlot} />
      <div data-testid="page">
        <PageAction>
          <button type="button">act</button>
        </PageAction>
      </div>
    </PageActionsContext.Provider>
  );
}

describe('PageAction', () => {
  it('moves the action into the slot the frame provides', () => {
    render(<Frame />);
    expect(within(screen.getByTestId('slot')).getByRole('button', { name: 'act' })).toBeInTheDocument();
    expect(within(screen.getByTestId('page')).queryByRole('button')).toBeNull();
  });

  it('stays in place without a slot and does not search the page for one', () => {
    render(
      <main>
        <div className="heading">
          <div className="actions" />
        </div>
        <div data-testid="page">
          <PageAction>
            <button type="button">act</button>
          </PageAction>
        </div>
      </main>,
    );
    expect(within(screen.getByTestId('page')).getByRole('button', { name: 'act' })).toBeInTheDocument();
  });
});
