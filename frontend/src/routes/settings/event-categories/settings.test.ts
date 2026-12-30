import { api, type User } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { currentUser } from '$lib/stores';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render } from 'vitest-browser-svelte';
import CategorySettings from './+page.svelte';

vi.mock('$lib/api', () => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), del: vi.fn() } }));
vi.mock('svelte-sonner', () => ({ toast: { error: vi.fn() } }));

const path = '/v1/event-type-categories';

beforeEach(async () => {
	vi.resetAllMocks();
	await setLocale('en');
	currentUser.set({ is_admin: true } as User);
});

afterEach(() => {
	cleanup();
	currentUser.set(null);
});

test('creates, renames and deletes a workspace category', async () => {
	vi.mocked(api.get).mockResolvedValue({ items: [] });
	vi.mocked(api.post).mockResolvedValue({ id: 'sales', name: 'Sales' });
	vi.mocked(api.patch).mockResolvedValue({ id: 'sales', name: 'Sales calls' });
	vi.mocked(api.del).mockResolvedValue(null);
	const view = await render(CategorySettings);

	await view.getByRole('textbox', { name: 'Category name' }).fill(' Sales ');
	await view.getByRole('button', { name: 'Add category' }).click();
	await expect.element(view.getByText('Sales', { exact: true })).toBeVisible();
	expect(api.post).toHaveBeenCalledWith(path, { name: 'Sales' });

	await view.getByRole('button', { name: 'Rename Sales', exact: true }).click();
	const row = view.getByRole('listitem');
	await expect.element(row.getByRole('textbox', { name: 'Category name' })).toHaveFocus();
	await row.getByRole('textbox', { name: 'Category name' }).fill('Sales calls');
	await row.getByRole('button', { name: 'Save', exact: true }).click();
	await expect.element(row.getByText('Sales calls', { exact: true })).toBeVisible();
	await expect.element(row.getByRole('button', { name: 'Rename Sales calls', exact: true })).toHaveFocus();
	expect(api.patch).toHaveBeenCalledWith(path + '/sales', { name: 'Sales calls' });

	await row.getByRole('button', { name: 'Delete Sales calls', exact: true }).click();
	const dialog = view.getByRole('alertdialog');
	await expect.element(dialog.getByText(/Event types in Sales calls will become uncategorized/)).toBeVisible();
	await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
	await expect.element(view.getByText('No event type categories yet.')).toBeVisible();
	expect(api.del).toHaveBeenCalledWith(path + '/sales');
});

test('allows retrying when categories fail to load', async () => {
	vi.mocked(api.get).mockRejectedValueOnce(new Error('Unavailable')).mockResolvedValueOnce({ items: [] });
	const view = await render(CategorySettings);

	await expect.element(view.getByRole('alert')).toHaveTextContent('Could not load event type categories.');
	await view.getByRole('button', { name: 'Try again' }).click();
	await expect.element(view.getByText('No event type categories yet.')).toBeVisible();
	expect(api.get).toHaveBeenCalledTimes(2);
});

test('only offers category management to workspace admins', async () => {
	currentUser.set({ is_admin: false } as User);
	const view = await render(CategorySettings);

	await expect.element(view.getByText('Admin access required.')).toBeVisible();
	expect(api.get).not.toHaveBeenCalled();
});
