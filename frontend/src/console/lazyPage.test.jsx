import { render, screen } from '@testing-library/react';
import { Suspense } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { I18nProvider } from '@/shared/i18n/I18nProvider';
import { lazyPage } from './lazyPage';

afterEach(() => {
  sessionStorage.clear();
  vi.unstubAllGlobals();
});
const show = (Page) =>
  render(
    <I18nProvider>
      <Suspense fallback="waiting">
        <Page />
      </Suspense>
    </I18nProvider>,
  );

it('shows the page once its file has arrived', async () => {
  show(lazyPage(async () => ({ Hello: () => <p>hello</p> }), 'Hello'));
  expect(screen.getByText('waiting')).toBeInTheDocument();
  expect(await screen.findByText('hello')).toBeInTheDocument();
});

it('reloads once when the file is gone and then explains itself', async () => {
  const reload = vi.fn();
  vi.stubGlobal('location', { ...window.location, reload });
  const gone = () => Promise.reject(new TypeError('Failed to fetch dynamically imported module'));
  show(lazyPage(gone, 'X')).unmount();
  await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
  show(lazyPage(gone, 'X'));
  expect(await screen.findByRole('alert')).toBeInTheDocument();
  expect(reload).toHaveBeenCalledTimes(1);
});
