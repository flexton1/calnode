import { api, type Webhook, type WebhookDelivery } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { cleanup, render } from 'vitest-browser-svelte';
import WebhooksPage from './+page.svelte';

vi.mock('$lib/api', () => ({ api: { get: vi.fn(), post: vi.fn(), patch: vi.fn() } }));

const endpoint = 'https://n8n.example.com/webhook/new-booking';
const eventTypes = [
	{ id: 'intro', name: 'Intro call', slug: 'intro-call', owned: true },
	{ id: 'demo', name: 'Product demo', slug: 'product-demo', owned: false }
];

function mockWebhooks(items: Webhook[] = []) {
	vi.mocked(api.get).mockImplementation(async <T>(path: string): Promise<T> => {
		if (path === '/v1/webhooks') return { items } as T;
		if (path === '/v1/event-types') return { items: eventTypes } as T;
		throw new Error(`Unexpected GET ${path}`);
	});
}

beforeEach(async () => {
	vi.resetAllMocks();
	await setLocale('en');
	mockWebhooks();
	vi.mocked(api.post).mockImplementation(async <T>(path: string, request?: unknown): Promise<T> => {
		if (path === '/v1/webhooks') return {} as T;
		if (path !== '/v1/webhooks/preview') throw new Error(`Unexpected POST ${path}`);
		const { format, event, fields } = request as { format: string; event: string; fields?: string[] };
		return (format === 'calendly'
			? { event: 'invitee.created', payload: { email: 'guest@example.com' } }
			: { event, data: !fields?.length || fields.includes('id') ? { id: 'sample' } : {} }) as T;
	});
});

afterEach(cleanup);

describe('webhook settings', () => {
	test('previews the Calendly body and requires a selection for filtered delivery', async () => {
		const page = await render(WebhooksPage);
		await page.getByRole('button', { name: 'New webhook' }).click();
		await page.getByLabelText('Endpoint URL').fill(endpoint);
		await page.getByLabelText('Payload format').selectOptions('calendly');
		await expect.element(page.getByRole('region', { name: 'Request body preview' })).toHaveTextContent('invitee.created');
		await expect.element(page.getByRole('button', { name: 'Copy JSON' })).toBeEnabled();
		await page.getByLabelText('Event types', { exact: true }).selectOptions('selected');
		await page.getByRole('button', { name: 'Create webhook' }).click();
		await expect.element(page.getByRole('alert')).toHaveTextContent('Select at least one event type.');
		expect(api.post).not.toHaveBeenCalledWith('/v1/webhooks', expect.anything());

		await page.getByRole('checkbox', { name: /Product demo/ }).click();
		await page.getByRole('button', { name: 'Create webhook' }).click();
		expect(api.post).toHaveBeenCalledWith('/v1/webhooks', {
			url: endpoint,
			format: 'calendly',
			events: ['booking.created'],
			event_type_ids: ['demo']
		});
	});

	test('previews the selected Calnode event and reflects the fields chosen', async () => {
		const page = await render(WebhooksPage);
		await page.getByRole('button', { name: 'New webhook' }).click();
		await page.getByLabelText('Preview event').selectOptions('booking.cancelled');
		const preview = page.getByRole('region', { name: 'Request body preview' });
		await expect.element(preview).toHaveTextContent('booking.cancelled');
		await expect.element(preview).toHaveTextContent('sample');

		await expect.element(page.getByRole('checkbox', { name: /Attendee email/ })).toBeVisible();
		await page.getByRole('checkbox', { name: 'Booking reference', exact: true }).click();
		await expect.element(preview).toHaveTextContent('booking.cancelled');
		await expect.element(preview).not.toHaveTextContent('sample');
	});

	test('changes an existing webhook from selected event types to all', async () => {
		mockWebhooks([{
			id: 'webhook1', url: endpoint, events: ['booking.created'], format: 'calendly',
			event_type_ids: ['intro'], is_active: true, created_at: '2026-01-01T12:00:00Z'
		}]);
		const page = await render(WebhooksPage);
		await page.getByRole('button', { name: 'Edit webhook' }).click();
		await expect.element(page.getByRole('checkbox', { name: /Intro call/ })).toBeChecked();
		await expect.element(page.getByLabelText('Payload format')).toBeDisabled();
		await page.getByLabelText('Event types', { exact: true }).selectOptions('all');
		await page.getByRole('button', { name: 'Save', exact: true }).click();
		expect(api.patch).toHaveBeenCalledWith('/v1/webhooks/webhook1', {
			events: ['booking.created'], event_type_ids: []
		});
	});

	test('requires HTTPS for new webhooks and allows edits to saved HTTP webhooks', async () => {
		const savedURL = 'http://legacy.example.com/webhook';
		mockWebhooks([{
			id: 'legacy', url: savedURL, events: ['booking.created', 'booking.created', 'booking.cancelled'],
			fields: ['id'], event_type_ids: ['intro', 'intro'], is_active: true, created_at: '2026-01-01T12:00:00Z'
		}]);
		const page = await render(WebhooksPage);
		await page.getByRole('button', { name: 'New webhook' }).click();
		await page.getByLabelText('Endpoint URL').fill(savedURL);
		await page.getByRole('button', { name: 'Create webhook' }).click();
		await expect.element(page.getByRole('alert')).toHaveTextContent('URL must start with https://.');
		expect(api.post).not.toHaveBeenCalledWith('/v1/webhooks', expect.anything());

		await page.getByRole('button', { name: 'Edit webhook' }).click();
		await expect.element(page.getByLabelText('Preview event').getByRole('option')).toHaveLength(2);
		await page.getByRole('checkbox', { name: 'Booking reference', exact: true }).click();
		const preview = page.getByRole('region', { name: 'Request body preview' });
		await expect.element(preview).toHaveTextContent('Calnode sends its default fields when no fields are selected.');
		await expect.element(preview).toHaveTextContent('sample');
		await page.getByRole('button', { name: 'Save', exact: true }).click();
		expect(api.patch).toHaveBeenCalledWith('/v1/webhooks/legacy', {
			events: ['booking.created', 'booking.cancelled'], fields: [], event_type_ids: ['intro']
		});
	});

	test('keeps the current webhook deliveries visible when an older request finishes later', async () => {
		const webhooks: Webhook[] = [
			{ id: 'first', url: 'https://first.example.com', events: ['booking.created'], is_active: true, created_at: '2026-01-01T12:00:00Z' },
			{ id: 'second', url: 'https://second.example.com', events: ['booking.created'], is_active: true, created_at: '2026-01-01T12:00:00Z' }
		];
		const firstDelivery: WebhookDelivery = {
			id: 'first-delivery', webhook_id: 'first', event: 'booking.created', status: 'success',
			response_status: 200, attempt_count: 1
		};
		const secondDelivery: WebhookDelivery = {
			id: 'second-delivery', webhook_id: 'second', event: 'booking.created', status: 'success',
			response_status: 204, attempt_count: 1
		};
		const firstResponse = Promise.withResolvers<{ items: WebhookDelivery[] }>();
		mockWebhooks(webhooks);
		const getSettings = vi.mocked(api.get).getMockImplementation()!;
		vi.mocked(api.get).mockImplementation(async <T>(path: string): Promise<T> => {
			if (path === '/v1/webhooks/first/deliveries') return await firstResponse.promise as T;
			if (path === '/v1/webhooks/second/deliveries') return { items: [secondDelivery] } as T;
			return getSettings(path) as Promise<T>;
		});

		const page = await render(WebhooksPage);
		for (const webhook of webhooks) {
			await page.getByRole('row').filter({ hasText: webhook.url }).getByRole('button', { name: 'Recent deliveries' }).click();
		}
		await expect.element(page.getByRole('cell', { name: '204', exact: true })).toBeVisible();
		await expect.element(page.getByText('success', { exact: true })).toHaveClass('text-green-700');
		firstResponse.resolve({ items: [firstDelivery] });
		await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
		await expect.element(page.getByRole('cell', { name: '204', exact: true })).toBeVisible();
		await expect.element(page.getByRole('cell', { name: '200', exact: true })).not.toBeInTheDocument();
	});
});
