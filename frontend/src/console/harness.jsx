// Test helper: renders the whole console against stubbed API replies.
import { act, fireEvent, screen } from '@testing-library/react';
import { BrowserRouter } from 'react-router-dom';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { setTheme } from '@/shared/theme';
import { Console } from './Console';
import { preloadPages } from './lazyPage';

// Loading on demand has its own test; here every page is at hand.
await preloadPages();

export const peer = {
  id: 'exit-01',
  publicKey: 'key',
  weight: 1,
  endpoints: [{ transport: 'tcp', ports: [443] }],
  health: { state: 'up', bytesSent: 0, bytesRecv: 0 },
};
export const tunnel = {
  id: 'edge-01',
  name: 'edge-01',
  mode: 'relay',
  enabled: true,
  state: 'ready',
  routing: 'standby',
  profile: 'stable',
  activeLanes: 1,
  readyMembers: 1,
  totalMembers: 1,
  failoverAfterSeconds: 6,
  failbackAfterSeconds: 15,
  members: [{ peerId: 'exit-01', role: 'exit', weight: 1, enabled: true, ready: true, paths: [] }],
  services: [
    { id: 'svc-443', kind: 'port', port: 443, targetPort: 443, protocols: ['tcp'], bind: '0.0.0.0' },
  ],
};
const status = {
  nodeId: 'iran-01',
  role: 'hybrid',
  uptimeSec: 93784,
  sessions: 2,
  streams: 1,
  bytesIn: 10,
  bytesOut: 20,
  cpuPct: 14,
  memPct: 10,
  peers: [],
};

const ok = (body) => ({ status: 200, body });
export function renderConsole(route, extra = {}, { locale = 'en', role = 'owner', browser = false } = {}) {
  localStorage.clear();
  localStorage.setItem('marmot.locale', locale);
  setTheme('dark');
  window.history.replaceState(null, '', '/' + route);
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
  Element.prototype.scrollIntoView = () => {};
  window.scrollTo = () => {};
  Element.prototype.scrollTo = () => {};
  vi.stubGlobal(
    'WebSocket',
    class {
      close() {}
      send() {}
      addEventListener() {}
      removeEventListener() {}
    },
  );
  const routes = {
    '/node/status': status,
    '/fleet': { nodes: [] },
    '/peers': [peer],
    '/tunnels': { tunnels: [tunnel], version: 'v1' },
    '/steering': { ports: [] },
    '/recovery': [],
    ...extra,
  };
  const calls = stubFetchRoutes(
    Object.fromEntries(
      Object.entries(routes).map(([k, v]) => {
        const [method, path] = k.includes(' ') ? k.split(' ') : ['', k];
        const reply = typeof v === 'function' ? v : () => ok(v);
        return [(method ? method + ' ' : '') + '/api/v1' + path, reply];
      }),
    ),
  );
  const app = browser ? (
    <BrowserRouter>
      <Console />
    </BrowserRouter>
  ) : (
    <Console />
  );
  const view = renderWithProviders(app, {
    route: '/' + route,
    withRouter: !browser,
    me: { id: '1', username: 'localowner', role, totpEnabled: false, csrfToken: 'x' },
  });
  return { ...view, calls };
}
export const click = async (name, index = 0) => {
  const found = await screen.findAllByRole('button', { name });
  await act(async () => {
    fireEvent.click(found[index]);
    await new Promise((done) => setTimeout(done));
  });
};
export const type = (label, value) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
