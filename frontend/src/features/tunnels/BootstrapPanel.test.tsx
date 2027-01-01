import { fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { api } from '@/shared/api/client';
import { BootstrapPanel } from './BootstrapPanel';

afterEach(() => {
  vi.restoreAllMocks();
});
const plan = {
  id: 'link1',
  entries: [{ id: 'one', ip: '192.0.2.1', sshPort: 22 }],
  exits: [{ id: 'two', ip: '198.51.100.1', sshPort: 22 }],
  listenPort: 9000,
  targetPort: 8443,
  transportPort: 19000,
};
it('reviews pinned hosts and submits only the revision and plan after confirmation', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'reviewed', plans: [plan] },
    response: new Response(),
  } as never);
  const post = vi
    .spyOn(api, 'POST')
    .mockResolvedValue({ data: { stage: 'ready' }, response: new Response() } as never);
  renderWithProviders(<BootstrapPanel fa={false} />);
  fireEvent.click(screen.getByRole('button', { name: /Install on fresh servers/ }));
  expect(await screen.findByText(/192.0.2.1/)).toBeVisible();
  expect(screen.getByText('19002–19003')).toBeVisible();
  expect(screen.getByText('19004–19005')).toBeVisible();
  expect(screen.getByText('19006–19007')).toBeVisible();
  expect(screen.getByText('19008–19009')).toBeVisible();
  expect(screen.getByText(/Further ranges in steps of 2 through 65535/)).toBeVisible();
  fireEvent.click(screen.getByText('Review installation'));
  fireEvent.click(screen.getByText('Cancel'));
  expect(post).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Review installation'));
  fireEvent.click(screen.getByText('Confirm and install group'));
  await waitFor(() => {
    expect(post).toHaveBeenCalledWith('/fleet/bootstrap', { body: { id: 'link1', revision: 'reviewed' } });
  });
  expect(await screen.findByText(/Group installed/)).toBeVisible();
});
it('shows rollback uncertainty instead of success', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'r', plans: [plan] },
    response: new Response(),
  } as never);
  vi.spyOn(api, 'POST').mockResolvedValue({
    data: { stage: 'start', host: 'one', unconfirmed: ['two'] },
    response: new Response(),
  } as never);
  renderWithProviders(<BootstrapPanel fa={true} />);
  fireEvent.click(screen.getByText(/نصب گروهی/));
  fireEvent.click(await screen.findByText('بازبینی نصب'));
  fireEvent.click(screen.getByText('تأیید و نصب گروه'));
  expect(await screen.findByRole('alert')).toHaveTextContent('تأیید نشد');
  expect(screen.getByRole('alert')).toHaveTextContent('two');
});

it('adds a backup and persists a draft without SSH', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'r', plans: [], modes: ['tcp+udp', 'https'] },
    response: new Response(),
  } as never);
  const put = vi
    .spyOn(api, 'PUT')
    .mockResolvedValue({ response: new Response(null, { status: 204 }), data: undefined } as never);
  const post = vi.spyOn(api, 'POST');
  renderWithProviders(<BootstrapPanel fa={false} />);
  fireEvent.click(screen.getByText(/Install on fresh/));
  fireEvent.click(await screen.findByText('New group'));
  fireEvent.click(screen.getByText('Add backup'));
  fireEvent.change(screen.getByLabelText('Transport method'), { target: { value: 'https' } });
  fireEvent.change(screen.getByLabelText('Group ID'), { target: { value: 'group' } });
  for (const [i, input] of screen.getAllByLabelText(/Node ID/).entries()) {
    fireEvent.change(input, { target: { value: 'host' + String(i) } });
    fireEvent.change(screen.getAllByLabelText(/^IP /)[i] as HTMLInputElement, {
      target: { value: '192.0.2.' + String(i + 1) },
    });
  }
  fireEvent.change(screen.getByLabelText('Routing'), { target: { value: 'balanced' } });
  fireEvent.change(screen.getByLabelText('Minimum healthy lanes'), { target: { value: '3' } });
  expect(screen.getByText('Save without installing')).toBeDisabled();
  fireEvent.change(screen.getByLabelText('Active lanes'), { target: { value: '4' } });
  fireEvent.change(screen.getByLabelText('Warm standby lanes'), { target: { value: '1' } });
  fireEvent.click(screen.getByLabelText(/Adapt TCP lanes/));
  fireEvent.click(screen.getByText('Save without installing'));
  await waitFor(() => {
    expect(put).toHaveBeenCalledWith('/fleet/bootstrap', {
      body: {
        revision: 'r',
        delete: false,
        plan: {
          ...plan,
          mode: 'https',
          id: 'group',
          routing: 'balanced',
          lanes: { active: 4, warm: 1, ready: 3, adaptive: true },
          entries: [{ id: 'host0', ip: '192.0.2.1', sshPort: 22 }],
          exits: [
            { id: 'host1', ip: '192.0.2.2', sshPort: 22 },
            { id: 'host2', ip: '192.0.2.3', sshPort: 22 },
          ],
        },
      },
    });
  });
  expect(post).not.toHaveBeenCalled();
});

it('edits data paths independently of SSH and saves per-server overrides', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: {
      revision: 'v',
      plans: [{ ...plan, extraModes: ['tls'] }],
      editable: ['link1'],
      modes: ['tcp+udp', 'tcp', 'udp', 'tls', 'https'],
      widths: { link1: 3 },
    },
    response: new Response(),
  } as never);
  const put = vi
    .spyOn(api, 'PUT')
    .mockResolvedValue({ response: new Response(null, { status: 204 }), data: undefined } as never);
  renderWithProviders(<BootstrapPanel fa={false} />);
  fireEvent.click(screen.getByText(/Install on fresh/));
  expect(await screen.findByText('19003–19005')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: /Edit link1/ }));
  fireEvent.click(screen.getByLabelText('https'));
  fireEvent.change(screen.getAllByLabelText(/Data IPs/)[0] as HTMLInputElement, {
    target: { value: '192.0.2.3، 192.0.2.4' },
  });
  fireEvent.click(screen.getAllByLabelText('Override server lanes')[1] as HTMLInputElement);
  fireEvent.change(screen.getAllByLabelText('Active lanes')[1] as HTMLInputElement, {
    target: { value: '5' },
  });
  fireEvent.click(screen.getAllByLabelText(/Adapt TCP lanes/)[1] as HTMLInputElement);
  fireEvent.click(screen.getAllByLabelText('Restrict server transports')[0] as HTMLInputElement);
  fireEvent.click(screen.getByLabelText('udp'));
  expect(screen.getByText('Save without installing')).toBeDisabled();
  fireEvent.click(screen.getByLabelText('udp'));
  fireEvent.click(screen.getByText('Save without installing'));
  await waitFor(() => {
    expect(put).toHaveBeenCalledWith('/fleet/bootstrap', {
      body: {
        revision: 'v',
        delete: false,
        plan: {
          ...plan,
          mode: 'tcp+udp',
          extraModes: ['tls', 'https'],
          entries: [
            {
              ...plan.entries[0],
              dataIPs: ['192.0.2.3', '192.0.2.4'],
              modes: ['tcp', 'tls', 'https', 'udp'],
            },
          ],
          exits: [{ ...plan.exits[0], lanes: { active: 5, warm: 0, ready: 1, adaptive: true } }],
        },
      },
    });
  });
});

it('requires explicit upgrade confirmation for the reviewed digest', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'r2', plans: [plan], installed: { link1: 'old' }, candidate: 'new' },
    response: new Response(),
  } as never);
  const post = vi
    .spyOn(api, 'POST')
    .mockResolvedValue({ data: { stage: 'ready' }, response: new Response() } as never);
  renderWithProviders(<BootstrapPanel fa={false} />);
  fireEvent.click(screen.getByText(/Install on fresh/));
  fireEvent.click(await screen.findByText('Review upgrade'));
  expect(screen.getByText(/active streams to finish/)).toBeVisible();
  expect(post).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Confirm group upgrade'));
  expect(await screen.findByText(/Upgrade verified/)).toBeVisible();
  expect(post).toHaveBeenCalledWith('/fleet/bootstrap', {
    body: { id: 'link1', revision: 'r2', upgrade: true },
  });
});

it('blocks new installs and upgrades while recovery is pending', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'pending', pending: true, plans: [plan] },
    response: new Response(),
  } as never);
  renderWithProviders(<BootstrapPanel fa={false} />);
  fireEvent.click(screen.getByText(/Install on fresh/));
  expect(await screen.findByText(/recovery is pending/)).toBeVisible();
  expect(screen.getByText('Review installation')).toBeDisabled();
  expect(screen.queryByText('New group')).not.toBeInTheDocument();
});

it('pins installed SSH hosts and applies reviewed multi-tunnel edits with a revision', async () => {
  vi.spyOn(api, 'GET').mockResolvedValue({
    data: { revision: 'original', plans: [plan], installed: { link1: 'old' }, candidate: 'old' },
    response: new Response(),
  } as never);
  const post = vi
    .spyOn(api, 'POST')
    .mockResolvedValue({ data: { stage: 'ready' }, response: new Response() } as never);
  renderWithProviders(<BootstrapPanel fa={false} />);
  fireEvent.click(screen.getByText(/Install on fresh/));
  fireEvent.click(await screen.findByRole('button', { name: /Edit link1/ }));
  expect(screen.getByDisplayValue('192.0.2.1')).toBeDisabled();
  expect(screen.queryByText('Delete plan')).toBeNull();
  fireEvent.click(screen.getByText('Add tunnel'));
  const change = (name: string, value: string) => {
    fireEvent.change(screen.getByLabelText(name), { target: { value } });
  };
  change('Tunnel ID', 'blue');
  change('Service ID', 'web');
  change('Service listener', '9000');
  change('Service target', '8443');
  expect(screen.getByText('Review changes')).toBeDisabled();
  change('Service listener', '9001');
  fireEvent.click(screen.getByText('Review changes'));
  expect(post).not.toHaveBeenCalled();
  expect(screen.getByLabelText('Tunnel ID')).toBeDisabled();
  fireEvent.click(screen.getByText('Apply group changes'));
  await waitFor(() => {
    expect(post).toHaveBeenCalledWith('/fleet/bootstrap', {
      body: {
        id: plan.id,
        revision: 'original',
        reconfigure: {
          ...plan,
          tunnels: [
            {
              id: 'blue',
              services: [{ id: 'web', listenPort: 9001, targetPort: 8443, protocol: 'tcp+udp' }],
            },
          ],
        },
      },
    });
  });
});
