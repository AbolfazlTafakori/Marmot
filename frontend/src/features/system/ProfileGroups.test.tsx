import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders, stubFetchRoutes } from '@/test/render';
import { ProfileGroups } from './ProfileGroups';
afterEach(() => {
  vi.unstubAllGlobals();
});
it('previews both ends and invalidates confirmation on edit', async () => {
  const path = '/api/v1/system/profile-groups';
  const calls: string[] = [];
  let round = 0;
  stubFetchRoutes({
    ['GET ' + path]: { status: 200, body: ['edge'] },
    ['POST ' + path]: (req) => {
      void req.json().then((v: { action: string }) => {
        calls.push(v.action);
      });
      const n = round++;
      return {
        status: 200,
        body: [0, 1].map((side) => ({
          group: 'edge',
          side,
          unit: 'marmot-awg@edge',
          value: {
            revision: n === 3 ? 'new' : 'old',
            profile: {
              mode: 'awg',
              role: side ? 'client' : 'server',
              addr: '192.0.2.1:1194',
              device: 'mt0',
              mtu: n === 0 ? 1400 : n === 1 ? 1350 : 1320,
            },
          },
        })),
      };
    },
  });
  const user = userEvent.setup();
  renderWithProviders(<ProfileGroups fa={false} />);
  await user.click(screen.getByText('Manage server groups'));
  await user.click(await screen.findByText('edge'));
  await user.click(screen.getByText('Load profiles'));
  for (const value of ['1350', '1320']) {
    const inputs = await screen.findAllByLabelText('MTU');
    for (const el of inputs) {
      await user.clear(el);
      await user.type(el, value);
    }
    expect(screen.queryByText('Confirm group save')).toBeNull();
    await user.click(screen.getByText('Preview changes'));
    await screen.findByText('Confirm group save');
  }
  await user.click(screen.getByText('Confirm group save'));
  expect(await screen.findByText('Saved and verified.')).toBeInTheDocument();
  await waitFor(() => {
    expect(calls).toEqual(['load', 'preview', 'preview', 'apply']);
  });
});
