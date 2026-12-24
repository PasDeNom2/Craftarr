import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../../../i18n';
import { useAuthStore } from '../../../store';
import { useUpdateDialog } from '../../../hooks/useUpdate';
import { getUpdateStatus, startUpdate } from '../../../services/features/update';
import UpdateDialog from '../UpdateDialog';

vi.mock('../../../services/features/update', () => ({ getUpdateStatus: vi.fn(), startUpdate: vi.fn(), checkUpdate: vi.fn() }));

const base = { current: '1.0.0', latest: '1.1.0', available: true, notes: 'New things', unsupported: null, checkFailed: false, job: null };
const show = (status) => {
  getUpdateStatus.mockResolvedValue({ ...base, ...status });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <I18nProvider><UpdateDialog /></I18nProvider>
    </QueryClientProvider>,
  );
};

describe('UpdateDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.setItem('mcm_lang', 'en');
    useAuthStore.setState({ user: { username: 'root', role: 'admin' } });
    useUpdateDialog.setState({ open: true });
  });

  it('shows the release notes and starts the update', async () => {
    const job = { state: 'running', step: 'build', from: '1.0.0', to: '1.1.0', log: [] };
    startUpdate.mockImplementation(async () => { getUpdateStatus.mockResolvedValue({ ...base, job }); return job; });
    show({});
    expect(await screen.findByText('New things')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Update' }));
    expect(startUpdate).toHaveBeenCalledTimes(1);
    expect(await screen.findByText(/Building/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull();
  });

  it('explains a failure and offers to retry', async () => {
    show({ job: { state: 'failed', code: 'build', rolledBack: true, from: '1.0.0', to: '1.1.0', log: ['boom'] } });
    expect(await screen.findByRole('alert')).toHaveTextContent('Version 1.0.0 is still running');
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });

  it('gives the manual command when one-click update is not possible', async () => {
    show({ unsupported: 'not_docker' });
    expect(await screen.findByText(/git pull/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Update' })).toBeNull();
  });
});
