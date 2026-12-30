import { api, type EventType, type EventTypeHost } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { toast } from 'svelte-sonner';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render } from 'vitest-browser-svelte';
import { goto, page } from '../../../test-sveltekit';
import EventTypeEditor from './+page.svelte';

vi.mock('$lib/api', () => ({ api: { get: vi.fn(), patch: vi.fn(), post: vi.fn(), put: vi.fn() } }));
vi.mock('svelte-sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }));

const eventPath = '/v1/event-types/intro';
const host: EventTypeHost = { user_id: 'host', name: 'Casey Host', email: 'casey@example.com', role: 'rotation', priority: 0, archived: false };
const note = 'Please confirm your upcoming call.';

function mockEditor(mode: EventType['routing_mode'], hostItems: EventTypeHost[] | Promise<{ items: EventTypeHost[] }>) {
	let eventType = {
		slug: 'intro', name: 'Intro call', display_order: 0, duration_minutes: 30, slot_interval_minutes: 30,
		is_active: true, visibility: 'public', location_type: 'link', location_value: 'https://example.com/meet',
		buffer_before_minutes: 0, buffer_after_minutes: 0, min_notice_minutes: 0, max_future_days: 60,
		max_active_bookings: 1, acceptance_enabled: true, routing_mode: mode, rr_strategy: 'even', owner_id: 'host'
	};
	vi.mocked(api.get).mockImplementation(async <T>(path: string): Promise<T> => {
		const currentPath = `/v1/event-types/${eventType.slug}`;
		if (path === currentPath) return eventType as T;
		if (path === `${currentPath}/hosts`) return (Array.isArray(hostItems) ? { items: hostItems } : await hostItems) as T;
		if (path === '/v1/users') return [] as T;
		if (path === '/v1/teams') return { items: [] } as T;
		if (path === '/v1/calendar/status') return { connected: true, provider: 'google' } as T;
		if (path === '/v1/zoom/status') return { connected: false } as T;
		if (path === '/v1/event-type-categories') return { items: [{ id: 'csm', name: 'CSM Bookings' }] } as T;
		throw new Error(`Unexpected GET ${path}`);
	});
	vi.mocked(api.patch).mockImplementation(async <T>(path: string, patch?: unknown): Promise<T> => {
		if (path !== `/v1/event-types/${eventType.slug}`) throw new Error(`Unexpected PATCH ${path}`);
		const { hosts, ...settings } = patch as Partial<EventType> & { hosts?: Pick<EventTypeHost, 'user_id' | 'role' | 'priority'>[] };
		if (hosts) {
			const currentHosts = Array.isArray(hostItems) ? hostItems : (await hostItems).items;
			hostItems = hosts.map((host) => {
				const current = currentHosts.find((item) => item.user_id === host.user_id);
				if (!current) throw new Error(`Unknown host ${host.user_id}`);
				return { ...current, ...host };
			});
		}
		eventType = { ...eventType, ...settings };
		return eventType as T;
	});
	vi.mocked(api.post).mockResolvedValue({});
}

beforeEach(async () => {
	vi.resetAllMocks();
	await setLocale('en');
	page.set({ params: { slug: 'intro' }, url: new URL('http://localhost/admin/event-types/intro') });
});

afterEach(cleanup);

async function saveAcceptanceNote() {
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Acceptance', exact: true }).click();
	await view.getByRole('textbox', { name: /Add a custom note for attendees/ }).fill(note);
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => toast.success).toHaveBeenCalledWith('Changes saved');
	expect(api.patch).toHaveBeenCalledTimes(1);
	expect(api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({ msg_acceptance: note }));
	const patch = vi.mocked(api.patch).mock.calls[0][1];
	expect(patch).not.toHaveProperty('routing_mode');
	expect(patch).not.toHaveProperty('rr_strategy');
	expect(patch).not.toHaveProperty('hosts');
	expect(api.put).not.toHaveBeenCalled();
	return view;
}

test.each(['round_robin', 'collective'] as const)('saves acceptance settings when the saved %s host list is incomplete', async (mode) => {
	mockEditor(mode, [{ ...host, role: mode === 'round_robin' ? 'required' : 'optional' }]);
	const view = await saveAcceptanceNote();
	await view.getByRole('button', { name: 'Send test email', exact: true }).click();
	await expect.poll(() => api.post).toHaveBeenCalledWith(`${eventPath}/test-email`, { type: 'acceptance' });
});

test('saves acceptance settings while the assigned hosts are still loading', async () => {
	const response = Promise.withResolvers<{ items: EventTypeHost[] }>();
	mockEditor('round_robin', response.promise);
	const view = await saveAcceptanceNote();
	response.resolve({ items: [host] });
	await view.getByRole('button', { name: 'Hosts', exact: true }).click();
	await expect.element(view.getByText(host.name, { exact: true })).toBeVisible();
});

test('assigns and clears an event type category in the general settings', async () => {
	mockEditor('fixed', [{ ...host, role: 'required' }]);
	const view = await render(EventTypeEditor);
	const category = view.getByRole('combobox', { name: 'Category', exact: true });
	const save = view.getByRole('button', { name: 'Save changes', exact: true });

	await expect.element(category).toHaveValue('');
	await category.selectOptions('csm');
	await save.click();
	await expect.poll(() => api.patch).toHaveBeenNthCalledWith(1, eventPath, expect.objectContaining({ category_id: 'csm' }));
	await expect.element(save).toBeEnabled();
	await expect.element(category).toHaveValue('csm');

	await category.selectOptions('');
	await save.click();
	await expect.poll(() => api.patch).toHaveBeenNthCalledWith(2, eventPath, expect.objectContaining({ category_id: null }));
});

test('requires a host when the editor removes the last person in a rotation', async () => {
	mockEditor('round_robin', [host]);
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Hosts', exact: true }).click();
	await view.getByRole('button', { name: 'Remove', exact: true }).click();
	await view.getByRole('button', { name: 'Acceptance', exact: true }).click();
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => toast.error).toHaveBeenCalledWith('Add at least one person to the rotation');
	await expect.element(view.getByRole('heading', { name: 'Hosts', exact: true })).toBeVisible();
	expect(api.patch).not.toHaveBeenCalled();
	expect(api.put).not.toHaveBeenCalled();
});

test('updates the rotation in the same request and keeps active cohosts', async () => {
	const second = { ...host, user_id: 'second', name: 'Sam Host', priority: 1 };
	const cohost = { ...host, user_id: 'cohost', name: 'Required Host', role: 'required', priority: 2 } as const;
	const optional = { ...host, user_id: 'optional', name: 'Optional Host', role: 'optional', priority: 3 } as const;
	const archived = { ...host, user_id: 'archived', name: 'Archived Host', archived: true, priority: 4 };
	mockEditor('round_robin', [host, second, cohost, optional, archived]);
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Hosts', exact: true }).click();
	await expect.element(view.getByText(archived.name, { exact: true })).not.toBeInTheDocument();
	await view.getByRole('button', { name: 'Remove', exact: true }).nth(1).click();
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({
		hosts: [
			{ user_id: 'host', role: 'rotation', priority: 0 },
			{ user_id: 'cohost', role: 'required', priority: 2 },
			{ user_id: 'optional', role: 'optional', priority: 3 }
		]
	}));
	expect(api.put).not.toHaveBeenCalled();
	await expect.element(view.getByText(host.name, { exact: true })).toBeVisible();
	await expect.element(view.getByText(second.name, { exact: true })).not.toBeInTheDocument();
});

test('retries a rejected combined rename and host edit from the original address', async () => {
	const second = { ...host, user_id: 'second', name: 'Sam Host', priority: 1 };
	mockEditor('round_robin', [host, second]);
	vi.mocked(api.patch).mockRejectedValueOnce(new Error('Host update failed'));
	vi.mocked(goto).mockImplementation(async () => {
		page.set({ params: { slug: 'renamed' }, url: new URL('http://localhost/admin/event-types/renamed') });
	});
	const view = await render(EventTypeEditor);
	await view.getByRole('textbox', { name: 'Booking link' }).fill('renamed');
	await view.getByRole('button', { name: 'Hosts', exact: true }).click();
	await view.getByRole('button', { name: 'Remove', exact: true }).nth(1).click();
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => toast.error).toHaveBeenCalledWith('Host update failed');
	expect(goto).not.toHaveBeenCalled();
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => goto).toHaveBeenCalledWith('/event-types/renamed', { replaceState: true });
	const patch = expect.objectContaining({
		slug: 'renamed',
		hosts: [{ user_id: 'host', role: 'rotation', priority: 0 }]
	});
	expect(api.patch).toHaveBeenNthCalledWith(1, eventPath, patch);
	expect(api.patch).toHaveBeenNthCalledWith(2, eventPath, patch);
	expect(api.put).not.toHaveBeenCalled();
	await expect.element(view.getByText(host.name, { exact: true })).toBeVisible();
	await expect.element(view.getByText(second.name, { exact: true })).not.toBeInTheDocument();
});
