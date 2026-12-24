import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { I18nProvider } from '../../../i18n';
import { getPackCheck, repairPack } from '../../../services/features/pack-check';
import PackCheck from '../PackCheck';

vi.mock('../../../services/features/pack-check', () => ({ getPackCheck: vi.fn(), startPackCheck: vi.fn(), repairPack: vi.fn() }));

const file = (name, status) => ({ path: `mods/${name}`, name, status, title: null, size: 10, pageUrl: `https://exemple.test/${name}` });
const summary = { expected: 2, ok: 1, missing: 1, corrupted: 0, replaced: 0, disabled: 0, removed: 0, client: 0, extra: 0 };
const state = {
  supported: true, stale: false, job: null,
  report: { summary, files: [file('ok.jar', 'ok'), file('absent.jar', 'missing')], extra: [], checkedAt: '2026-01-01T00:00:00Z' },
};
const show = server => render(
  <QueryClientProvider client={new QueryClient()}>
    <I18nProvider><PackCheck server={{ id: 's', status: 'stopped', modpack_source: 'modrinth', ...server }} /></I18nProvider>
  </QueryClientProvider>,
);

describe('PackCheck', () => {
  beforeEach(() => { vi.clearAllMocks(); localStorage.setItem('mcm_lang', 'en'); getPackCheck.mockResolvedValue(state); });

  it('lists the missing files and downloads them', async () => {
    repairPack.mockResolvedValue({ ...state, job: { kind: 'repair', running: true, done: 0, total: 1, current: 'absent.jar' } });
    show();
    await userEvent.click(await screen.findByRole('button', { name: /show details/i }));
    expect(screen.getByText('absent.jar')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: /download missing files/i }));
    expect(repairPack).toHaveBeenCalledWith('s', undefined);
    expect(await screen.findByText('0 / 1')).toBeInTheDocument();
  });

  it('stays hidden for servers without a modpack', () => {
    const { container } = show({ modpack_source: 'vanilla' });
    expect(container).toBeEmptyDOMElement();
    expect(getPackCheck).not.toHaveBeenCalled();
  });
});
