import { screen } from '@testing-library/react';
import { renderWithProviders } from '@/test/render';
import { SettingsPage } from './SettingsPage';

describe('SettingsPage', () => {
  it('names the preferences card after both of its fields', () => {
    renderWithProviders(<SettingsPage />);
    expect(screen.getByRole('heading', { name: 'زبان و ظاهر' })).toBeInTheDocument();
    expect(screen.getByLabelText('زبان')).toBeInTheDocument();
    expect(screen.getByLabelText('ظاهر')).toBeInTheDocument();
  });
});
