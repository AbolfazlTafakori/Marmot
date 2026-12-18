import { fireEvent, screen, waitFor } from '@testing-library/react';
import { it, expect, vi, afterEach } from 'vitest';
import { api } from '@/shared/api/client';
import { renderWithProviders } from '@/test/render';
import { NewIndependentTunnel } from './NewIndependentTunnel';

// jsdom does not implement modal dialogs.
Object.assign(HTMLDialogElement.prototype, {
  showModal(this: HTMLDialogElement) {
    this.open = true;
  },
  close(this: HTMLDialogElement) {
    this.open = false;
  },
});
afterEach(() => {
  vi.restoreAllMocks();
});
it.each(['mixed', 'http_connect', 'socks5'])(
  'submits local %s service without a fixed destination',
  async (kind) => {
    const post = vi
      .spyOn(api, 'POST')
      .mockResolvedValue({ data: { version: 'v2', warnings: [] }, response: new Response() });
    renderWithProviders(<NewIndependentTunnel fa={false} peers={['peer']} close={vi.fn()} />);
    fireEvent.change(screen.getByLabelText('Tunnel ID'), { target: { value: 'local' } });
    fireEvent.change(screen.getByLabelText('Inbound'), { target: { value: kind } });
    expect(screen.queryByLabelText('Target port')).toBeNull();
    fireEvent.change(screen.getByLabelText('Local port'), { target: { value: '1080' } });
    fireEvent.click(screen.getByText('Create tunnel'));
    await waitFor(() => {
      expect(post.mock.calls[0]?.[0]).toBe('/tunnels');
      expect(post.mock.calls[0]?.[1]).toMatchObject({
        body: {
          mode: 'exit',
          services: [
            {
              id: 'svc-local',
              kind,
              bind: '127.0.0.1',
              port: 1080,
              class: 'tunneled',
              protocols: kind === 'http_connect' ? ['tcp'] : ['tcp', 'udp'],
            },
          ],
        },
      });
    });
  },
);
