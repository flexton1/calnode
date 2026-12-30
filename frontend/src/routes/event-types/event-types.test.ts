import { api, type EventType, type User } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { currentUser } from '$lib/stores';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { userEvent } from 'vitest/browser';
import { cleanup, render } from 'vitest-browser-svelte';
import EventTypes from './+page.svelte';

vi.mock('$lib/api', () => ({ api: { get: vi.fn(), post: vi.fn() } }));
vi.mock('svelte-sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }));

const eventsPath = '/v1/event-types';
const categoriesPath = '/v1/event-type-categories';
const mine = {
	id: 'mine', slug: 'my-demo', name: 'My demo', owned: true, is_active: true, duration_minutes: 30
} satisfies Partial<EventType>;
const other = { ...mine, id: 'other', slug: 'workspace-demo', name: 'Workspace demo', owned: false };

beforeEach(async () => {
	vi.resetAllMocks();
	await setLocale('en');
	currentUser.set({ is_admin: true } as User);
});

afterEach(() => {
	cleanup();
	currentUser.set(null);
});

test('keeps the latest event list when an older scope request finishes late', async () => {
	const workspace = Promise.withResolvers<{ items: typeof other[] }>();
	vi.mocked(api.get).mockImplementation(async (path) => {
		if (path === categoriesPath) return { items: [] };
		if (path === eventsPath + '?scope=all') return workspace.promise;
		return { items: [mine] };
	});

	const view = await render(EventTypes);
	await expect.element(view.getByRole('link', { name: 'My demo' })).toHaveAttribute('href', '/event-types/my-demo');
	await view.getByRole('button', { name: 'All event types' }).click();
	const previous = vi.mocked(api.get).mock.calls.find(([path]) => path === eventsPath + '?scope=all');
	expect(previous?.[1]?.aborted).toBe(false);
	await view.getByRole('button', { name: 'My event types' }).click();
	expect(previous?.[1]?.aborted).toBe(true);
	workspace.resolve({ items: [other] });

	await expect.element(view.getByRole('link', { name: 'My demo' })).toBeVisible();
	await expect.element(view.getByRole('link', { name: 'Workspace demo' })).not.toBeInTheDocument();
});

test('recovers a failed category lookup and assigns a category when creating an event type', async () => {
	let categoryRequests = 0;
	vi.mocked(api.get).mockImplementation(async (path) => {
		if (path !== categoriesPath) return { items: [] };
		if (++categoryRequests === 1) throw new Error('Temporarily unavailable');
		return { items: [{ id: 'sales', name: 'Sales' }] };
	});
	vi.mocked(api.post).mockResolvedValue(mine);

	const view = await render(EventTypes);
	await view.getByRole('button', { name: 'New event type' }).click();
	await expect.element(view.getByRole('combobox', { name: 'Category' })).toBeDisabled();
	await view.getByRole('button', { name: 'Try again' }).click();
	await view.getByRole('combobox', { name: 'Category' }).selectOptions('sales');
	await view.getByRole('textbox', { name: 'Name', exact: true }).fill('My demo');
	const slug = view.getByRole('textbox', { name: 'Slug (URL)' });
	await slug.fill('my-demo');
	await userEvent.keyboard('{Enter}');
	await expect.poll(() => api.post).toHaveBeenCalledWith(eventsPath, expect.objectContaining({
		category_id: 'sales'
	}));
});
