import { api, type EventType, type User } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { authStatus, currentUser } from '$lib/stores';
import { createRawSnippet } from 'svelte';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { page as browserPage } from 'vitest/browser';
import { cleanup, render } from 'vitest-browser-svelte';
import { page } from '../test-sveltekit';
import Layout from './+layout.svelte';
import Home from './+page.svelte';
import BookingLinks from './booking-links/+page.svelte';
import EventTypes from './event-types/+page.svelte';

vi.mock('$lib/api', () => ({ api: { get: vi.fn() } }));

const member = {
	id: 'member-1', name: 'Avery Baker', handle: 'avery', timezone: 'UTC', is_admin: false
} satisfies Partial<User>;

const intro = {
	id: 'intro', slug: 'intro', name: 'Intro call', duration_minutes: 30, is_active: true, owned: true
} satisfies Partial<EventType>;
const followUp = { ...intro, id: 'follow-up', slug: 'follow-up', name: 'Follow-up' };
const inactive = { ...intro, id: 'inactive', slug: 'inactive', name: 'Inactive call', is_active: false };
const archived = { ...intro, id: 'archived', slug: 'archived', name: 'Archived call', archived: true };

function setRoute(id: string, pathname = id) {
	const route = { route: { id }, params: {}, url: new URL(pathname, window.location.origin) };
	page.set(route);
}

function mockRequests(eventTypes: Partial<EventType>[] = [intro, followUp, inactive, archived]) {
	vi.mocked(api.get).mockImplementation(async <T>(path: string) => {
		switch (path) {
			case '/v1/users/me': return member as T;
			case '/v1/auth/status': return { demo_mode: false } as T;
			case '/version': return { version: 'test' } as T;
			case '/v1/calendar/status': return { connected: true, configured: true } as T;
			case '/v1/availability-rules': return { items: [{ id: 'default' }] } as T;
			case '/v1/event-types': return { items: eventTypes } as T;
			case '/v1/event-type-categories': return { items: [] } as T;
			default: throw new Error(`Unexpected GET ${path}`);
		}
	});
}

beforeEach(async () => {
	await setLocale('en');
	authStatus.set({ demo_mode: false });
	setRoute('/');
	mockRequests();
});

afterEach(() => {
	cleanup();
	vi.restoreAllMocks();
	vi.mocked(api.get).mockReset();
	currentUser.set(null);
});

test('keeps booking analytics on Home and links to the booking links tab', async () => {
	const view = await render(Home);
	const tabs = view.getByRole('navigation', { name: 'Home' });
	await expect.element(view.getByRole('heading', { name: 'Booking analytics' })).toBeVisible();
	await expect.element(tabs.getByRole('link', { name: 'Dashboard' })).toHaveAttribute('aria-current', 'page');
	await expect.element(tabs.getByRole('link', { name: 'Booking links' })).toHaveAttribute('href', '/booking-links');
	await expect.element(tabs.getByRole('link', { name: 'Event types' })).not.toBeInTheDocument();
});

test('shows and copies active booking links and the profile link from the Home tab', async () => {
	setRoute('/booking-links');
	const writeText = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue();
	const view = await render(BookingLinks);
	const tabs = view.getByRole('navigation', { name: 'Home' });
	await expect.element(tabs.getByRole('link', { name: 'Booking links' })).toHaveAttribute('aria-current', 'page');
	await expect.element(tabs.getByRole('link', { name: 'Dashboard' })).toHaveAttribute('href', '/');

	const bookingUrl = `${window.location.origin}/book/intro`;
	const profileUrl = `${window.location.origin}/u/avery`;
	for (const url of [bookingUrl, `${window.location.origin}/book/follow-up`, profileUrl]) {
		await expect.element(view.getByRole('link', { name: url, exact: true })).toHaveAttribute('href', url);
	}
	await expect.element(view.getByRole('link', { name: /\/book\/(inactive|archived)$/ })).not.toBeInTheDocument();
	await view.getByRole('button', { name: 'Copy', exact: true }).first().click();
	await expect.element(view.getByRole('button', { name: 'Copied!' })).toBeVisible();
	expect(writeText).toHaveBeenLastCalledWith(bookingUrl);
	await view.getByRole('button', { name: 'Copy', exact: true }).last().click();
	expect(writeText).toHaveBeenLastCalledWith(profileUrl);
});

test('links the setup checklist to Event Types when the member has no event types', async () => {
	setRoute('/booking-links');
	mockRequests([]);
	const view = await render(BookingLinks);
	await expect.element(view.getByRole('heading', { name: 'Getting started' })).toBeVisible();
	await expect.element(view.getByRole('link', { name: /Create your first event type/ })).toHaveAttribute('href', '/event-types');
});

test('highlights Home and Event Types separately in the sidebar for members', async ({ onTestFinished }) => {
	const { innerWidth, innerHeight } = window;
	onTestFinished(() => browserPage.viewport(innerWidth, innerHeight));
	await browserPage.viewport(1024, 768);

	const children = createRawSnippet(() => ({ render: () => '<div></div>' }));
	const view = await render(Layout, { props: { children } });
	const sidebar = view.getByRole('navigation');
	const home = sidebar.getByRole('link', { name: 'Home', exact: true });
	const eventTypes = sidebar.getByRole('link', { name: 'Event Types', exact: true });
	await expect.element(home).toHaveAttribute('href', '/');
	await expect.element(home).toHaveAttribute('aria-current', 'page');
	await expect.element(eventTypes).toHaveAttribute('href', '/event-types');
	await expect.element(eventTypes).not.toHaveAttribute('aria-current');

	setRoute('/booking-links');
	await expect.element(home).toHaveAttribute('aria-current', 'location');
	await expect.element(eventTypes).not.toHaveAttribute('aria-current');

	setRoute('/event-types');
	await expect.element(home).not.toHaveAttribute('aria-current');
	await expect.element(eventTypes).toHaveAttribute('aria-current', 'page');

	setRoute('/event-types/[slug]', '/event-types/intro');
	await expect.element(home).not.toHaveAttribute('aria-current');
	await expect.element(eventTypes).toHaveAttribute('aria-current', 'location');
});

test('shows the standalone Event Types management page with its editor links', async () => {
	setRoute('/event-types');
	const view = await render(EventTypes);
	await expect.element(view.getByRole('heading', { name: 'Event Types', level: 1 })).toBeVisible();
	await expect.element(view.getByRole('navigation', { name: 'Home' })).not.toBeInTheDocument();
	await expect.element(view.getByRole('button', { name: 'New event type' })).toBeVisible();
	await expect.element(view.getByRole('link', { name: 'Intro call' })).toHaveAttribute('href', '/event-types/intro');
});
