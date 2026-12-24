import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { I18nProvider } from '../../../i18n';
import { NoResults } from '../CatalogNotice';

const show = props => render(
  <MemoryRouter><I18nProvider><NoResults query="" filterCount={0} failing={[]} onRetry={vi.fn()} onClearFilters={vi.fn()} onClearSearch={vi.fn()} {...props} /></I18nProvider></MemoryRouter>,
);

describe('NoResults', () => {
  beforeEach(() => localStorage.setItem('mcm_lang', 'en'));

  it('says which source failed and links to the settings when the key is the problem', async () => {
    show({ query: 'atm10', failing: [{ id: 'curseforge', name: 'CurseForge', status: 'bad_key' }] });
    expect(await screen.findByText(/atm10/)).toBeInTheDocument();
    expect(screen.getByText(/CurseForge: API key rejected/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /open settings/i })).toHaveAttribute('href', '/settings');
  });

  it('offers to remove the filters', async () => {
    show({ filterCount: 2 });
    expect(await screen.findByRole('button', { name: /remove filters \(2\)/i })).toBeInTheDocument();
  });
});
