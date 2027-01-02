import { api, type EventType, type EventTypeHost } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { toast } from 'svelte-sonner';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { page as browser, userEvent } from 'vitest/browser';
import { cleanup, render } from 'vitest-browser-svelte';
import { goto, page } from '../../../test-sveltekit';
import EventTypeEditor from './+page.svelte';

vi.mock('$lib/api', () => ({ api: { get: vi.fn(), patch: vi.fn(), post: vi.fn(), put: vi.fn() } }));
vi.mock('svelte-sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }));

const eventPath = '/v1/event-types/intro';
const host: EventTypeHost = { user_id: 'host', name: 'Casey Host', email: 'casey@example.com', role: 'rotation', priority: 0, archived: false };
const note = 'Please confirm your upcoming call.';
const uploadedPhoto = 'iVBORw0KGgoAAAANSUhEUgAAABIAAAAOCAQAAACI04Q8AAAAEklEQVR4nGNw+08YMowqGt6KAGWpP/yPhQdNAAAAAElFTkSuQmCC';
const pastedPhoto = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR4nGMw+g8AAWYBMgcObPsAAAAASUVORK5CYII=';

function mockEditor(
	mode: EventType['routing_mode'],
	hostItems: EventTypeHost[] | Promise<{ items: EventTypeHost[] }>,
	settings: Partial<EventType> = {}
) {
	let eventType = {
		slug: 'intro', name: 'Intro call', display_order: 0, duration_minutes: 30, slot_interval_minutes: 30,
		is_active: true, visibility: 'public', location_type: 'link', location_value: 'https://example.com/meet',
		buffer_before_minutes: 0, buffer_after_minutes: 0, min_notice_minutes: 0, max_future_days: 60,
		max_active_bookings: 1, acceptance_enabled: true, routing_mode: mode, rr_strategy: 'even', owner_id: 'host',
		reminder_minutes: [180, 30], ...settings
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

async function openAcceptanceEditor() {
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Acceptance', exact: true }).click();
	return {
		view,
		editor: view.getByRole('textbox', { name: /Add a custom note for attendees/ }),
		save: view.getByRole('button', { name: 'Save changes', exact: true })
	};
}

function photoFile(name: string, base64: string) {
	const bytes = Uint8Array.from(atob(base64), (character) => character.charCodeAt(0));
	return new File([bytes], name, { type: 'image/png' });
}

function savedAcceptanceHTML() {
	const patch = vi.mocked(api.patch).mock.calls[0][1] as Partial<EventType>;
	return new DOMParser().parseFromString(patch.msg_acceptance_html ?? '', 'text/html');
}

async function saveAcceptanceNote() {
	const { view, editor, save } = await openAcceptanceEditor();
	await editor.fill(note);
	await save.click();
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

test('saves formatting in the acceptance note alongside a plain-text fallback', async () => {
	mockEditor('fixed', []);
	const { view, editor, save } = await openAcceptanceEditor();
	await editor.fill(note);
	await userEvent.keyboard('{Home}{Shift>}{End}{/Shift}');
	await view.getByRole('button', { name: 'Bold', exact: true }).click();
	await save.click();

	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({
		msg_acceptance: note,
		msg_acceptance_html: expect.stringMatching(/<(?:b|strong)>Please confirm your upcoming call\.<\/(?:b|strong)>/)
	}));
	await view.getByRole('button', { name: 'General', exact: true }).click();
	await view.getByRole('button', { name: 'Acceptance', exact: true }).click();
	expect(editor.element().querySelector('b, strong')?.textContent).toBe(note);
});

test('saves both uploaded and pasted photos inline in the acceptance note', async () => {
	mockEditor('fixed', []);
	const { view, editor, save } = await openAcceptanceEditor();
	await editor.fill(note);
	await expect.element(view.getByRole('button', { name: 'Add photos', exact: true })).toBeEnabled();
	const picker = view.container.querySelector<HTMLInputElement>('input[type="file"]');
	if (!picker) throw new Error('Acceptance photo picker is missing');
	await browser.elementLocator(picker).upload(photoFile('uploaded.png', uploadedPhoto));
	await expect.poll(() => editor.element().querySelectorAll('img').length).toBe(1);

	await editor.click();
	await userEvent.keyboard('{Control>}{End}{/Control}');
	const clipboard = new DataTransfer();
	clipboard.items.add(photoFile('pasted.png', pastedPhoto));
	editor.element().dispatchEvent(new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: clipboard }));
	await expect.poll(() => editor.element().querySelectorAll('img').length).toBe(2);
	await save.click();

	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({
		msg_acceptance: expect.stringContaining(note),
		msg_acceptance_html: expect.stringContaining(uploadedPhoto)
	}));
	expect(Array.from(savedAcceptanceHTML().images, (image) => image.getAttribute('src'))).toEqual([
		`data:image/png;base64,${uploadedPhoto}`,
		`data:image/png;base64,${pastedPhoto}`
	]);
});

test('updates the description of a saved photo and clears its HTML when removed', async () => {
	mockEditor('fixed', [], { msg_acceptance_html: `<img src="data:image/png;base64,${uploadedPhoto}" alt="Original">` });
	const { view, editor, save } = await openAcceptanceEditor();
	await editor.getByRole('img', { name: 'Original', exact: true }).click();
	await view.getByRole('textbox', { name: 'Photo description', exact: true }).fill('Calendar response example');
	await save.click();
	await expect.poll(() => api.patch).toHaveBeenNthCalledWith(1, eventPath, expect.objectContaining({
		msg_acceptance_html: expect.stringContaining('alt="Calendar response example"')
	}));

	await editor.getByRole('img', { name: 'Calendar response example', exact: true }).click();
	await view.getByRole('button', { name: 'Remove photo', exact: true }).click();
	await save.click();
	await expect.poll(() => api.patch).toHaveBeenNthCalledWith(2, eventPath, expect.objectContaining({
		msg_acceptance: '',
		msg_acceptance_html: ''
	}));
});

test('preserves safe formatting and links when pasting rich text into the acceptance note', async () => {
	mockEditor('fixed', []);
	const { editor, save } = await openAcceptanceEditor();
	await editor.click();
	const clipboard = new DataTransfer();
	clipboard.setData('text/html', '<p><strong>RSVP</strong> via <a href="https://example.com/invite">the invite</a> or <a href="javascript:void(0)">reply</a>.</p>');
	clipboard.setData('text/plain', 'RSVP via the invite or reply.');
	editor.element().dispatchEvent(new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: clipboard }));
	await expect.element(editor).toHaveTextContent('RSVP via the invite or reply.');
	await save.click();
	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({
		msg_acceptance: 'RSVP via the invite or reply.',
		msg_acceptance_html: expect.stringContaining('<strong>RSVP</strong>')
	}));
	expect(Array.from(savedAcceptanceHTML().links, (link) => link.getAttribute('href'))).toEqual(['https://example.com/invite']);
});

test('preserves a saved plain-text note with line breaks and literal markup', async () => {
	const legacy = 'Please accept the <invite>.\nUse your calendar to reply.';
	mockEditor('fixed', [], { msg_acceptance: legacy });
	const { editor, save } = await openAcceptanceEditor();
	await expect.element(editor).toHaveTextContent('Please accept the <invite>.');
	await expect.element(editor).toHaveTextContent('Use your calendar to reply.');
	expect(editor.element().querySelector('invite')).toBeNull();
	const updated = `${legacy}\nThank you.`;
	await editor.fill(updated);
	await save.click();
	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({
		msg_acceptance: updated,
		msg_acceptance_html: ''
	}));
});

test('omits an unchanged acceptance note and its photo when saving other settings', async () => {
	mockEditor('fixed', [], {
		msg_acceptance: note,
		msg_acceptance_html: `<strong>${note}</strong><img src="data:image/png;base64,${uploadedPhoto}" alt="Example">`
	});
	const view = await render(EventTypeEditor);
	await view.getByRole('combobox', { name: 'Category', exact: true }).selectOptions('csm');
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({ category_id: 'csm' }));
	const patch = vi.mocked(api.patch).mock.calls[0][1];
	expect(patch).not.toHaveProperty('msg_acceptance');
	expect(patch).not.toHaveProperty('msg_acceptance_html');
});

test('shows the two default reminders and leaves them unchanged when saving other settings', async () => {
	mockEditor('fixed', []);
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Notifications', exact: true }).click();
	await expect.element(view.getByRole('combobox', { name: 'Reminder 1', exact: true })).toHaveTextContent('3 hours before');
	await expect.element(view.getByRole('combobox', { name: 'Reminder 2', exact: true })).toHaveTextContent('30 minutes before');
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => api.patch).toHaveBeenCalledTimes(1);
	expect(vi.mocked(api.patch).mock.calls[0][1]).not.toHaveProperty('reminder_minutes');
});

test('edits and saves minute-level reminders for a group event', async () => {
	mockEditor('collective', [{ ...host, role: 'required' }], { reminder_minutes: [180, 45] });
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Notifications', exact: true }).click();
	const secondReminder = view.getByRole('combobox', { name: 'Reminder 2', exact: true });
	await expect.element(secondReminder).toHaveTextContent('45 minutes before');
	await secondReminder.click();
	await expect.element(browser.getByRole('option', { name: '3 hours before', exact: true })).toHaveAttribute('data-disabled');
	await browser.getByRole('option', { name: '30 minutes before', exact: true }).click();
	await view.getByRole('button', { name: 'Add reminder' }).click();
	await expect.element(view.getByRole('combobox', { name: 'Reminder 3', exact: true })).toHaveTextContent('15 minutes before');
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({ reminder_minutes: [180, 30, 15] }));
	await expect.element(secondReminder).toHaveTextContent('30 minutes before');
});

test('disables reminders when every reminder is removed', async () => {
	mockEditor('fixed', []);
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Notifications', exact: true }).click();
	await view.getByRole('button', { name: 'Remove reminder 2', exact: true }).click();
	await view.getByRole('button', { name: 'Remove reminder 1', exact: true }).click();
	await view.getByRole('button', { name: 'Save changes', exact: true }).click();
	await expect.poll(() => api.patch).toHaveBeenCalledWith(eventPath, expect.objectContaining({ reminder_minutes: [] }));
	await expect.element(view.getByText('Reminders are off for this event type.', { exact: true })).toBeVisible();
});

test('shows where to enable email delivery when reminders are scheduled', async () => {
	mockEditor('fixed', [], { email_ready: false });
	const view = await render(EventTypeEditor);
	await view.getByRole('button', { name: 'Notifications', exact: true }).click();
	await expect.element(view.getByRole('link', { name: 'Set up email delivery', exact: true }))
		.toHaveAttribute('href', expect.stringMatching(/\/settings\/email$/));
	await expect.element(view.getByRole('combobox', { name: 'Reminder 1', exact: true })).toBeEnabled();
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
