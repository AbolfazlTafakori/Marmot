import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import type { ReactElement } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { AuthContext, type Me, type Role } from '@/shared/auth/context';
import { I18nProvider } from '@/shared/i18n/I18nProvider';

const rank: Record<Role, number> = { viewer: 1, operator: 2, owner: 3 };

const defaultOwner: Me = {
  id: '1',
  username: 'admin',
  role: 'owner',
  totpEnabled: true,
  csrfToken: 'csrf-test',
  locale: 'fa',
};

/** Renders ui inside the app's providers with a fresh query cache. */
export function renderWithProviders(
  ui: ReactElement,
  opts?: { me?: Me | null; route?: string; withRouter?: boolean },
) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const me = opts?.me === undefined ? defaultOwner : opts.me;
  const can = (min: Role) => (me ? rank[me.role] >= rank[min] : false);
  const inner = opts?.withRouter ? (
    <MemoryRouter initialEntries={[opts.route ?? '/']}>{ui}</MemoryRouter>
  ) : (
    ui
  );
  return {
    qc,
    ...render(
      <QueryClientProvider client={qc}>
        <AuthContext.Provider value={{ me, loading: false, can }}>
          <I18nProvider>{inner}</I18nProvider>
        </AuthContext.Provider>
      </QueryClientProvider>,
    ),
  };
}

/** A fetch stub matching URL patterns or falling back to sequential responses. */
export function stubFetchRoutes(
  routes: Record<
    string,
    { status: number; body?: unknown } | ((req: Request) => { status: number; body?: unknown })
  >,
) {
  const calls: Request[] = [];
  const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const req =
      input instanceof Request ? input : new Request(new URL(String(input), 'http://panel.test'), init);
    calls.push(req);
    const url = new URL(req.url);
    const key = `${req.method} ${url.pathname}`;
    const handler = routes[key] ?? routes[url.pathname];
    const r =
      typeof handler === 'function'
        ? handler(req)
        : (handler ?? { status: 404, body: { code: 'not_found', message: key } });
    return Promise.resolve(
      new Response(r.body === undefined ? null : JSON.stringify(r.body), {
        status: r.status,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
  });
  vi.stubGlobal('fetch', fetchMock);
  return calls;
}

/** A fetch stub answering each call with the next response in order. */
export function stubFetch(responses: { status: number; body?: unknown }[]) {
  const calls: Request[] = [];
  const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const req =
      input instanceof Request ? input : new Request(new URL(String(input), 'http://panel.test'), init);
    calls.push(req);
    const r = responses.shift() ?? { status: 500 };
    return Promise.resolve(
      new Response(r.body === undefined ? null : JSON.stringify(r.body), {
        status: r.status,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
  });
  vi.stubGlobal('fetch', fetchMock);
  return calls;
}
