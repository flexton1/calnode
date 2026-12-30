import { api } from '$lib/api';
import { setLocale } from '$lib/i18n';
import { page as browserPage } from 'vitest/browser';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { cleanup, render } from 'vitest-browser-svelte';
import Dashboard from './Dashboard.svelte';
import {
	emptyFilters, PREFERENCES_KEY, presetRange, rangeLength, REPORT_ENDPOINT, reportPath,
	type DashboardReport
} from './report';

vi.mock('$lib/api', () => ({ api: { get: vi.fn() } }));

const report: DashboardReport = {
	from: '2026-11-01', to: '2026-11-30', prior_from: '2026-10-02', prior_to: '2026-10-31',
	timezone: 'UTC', reschedule_tracking_since: '2026-10-15',
	metrics: {
		created: { count: 32, previous: 20 },
		completed: { count: 18, previous: 20 },
		rescheduled: { count: 2, previous: 0 },
		canceled: { count: 4, previous: 3 },
		accepted: { count: 12, previous: 11 }
	},
	completed_trend: [{ date: '2026-11-01', count: 2 }, { date: '2026-11-02', count: 3 }],
	durations: [{ minutes: 30, count: 18 }],
	event_types: [{ id: 'sourcing', name: 'Sourcing interview', count: 13 }],
	weekdays: [{ day: 1, count: 7, hours: [{ hour: 10, count: 7 }] }],
	rsvp: [{ status: 'accepted', count: 12 }, { status: 'needs-action', count: 20 }],
	countries: [{ code: 'US', count: 15 }],
	questions: [{
		id: 'q1', label: 'Preferred role', event_type_id: 'sourcing', event_type_name: 'Sourcing interview',
		type: 'select', count: 16, answers: [{ value: 'Engineer', count: 12 }]
	}],
	hosts_most: [{ id: 'alex', name: 'Alex', count: 14 }],
	hosts_least: [{ id: 'lee', name: 'Lee', count: 1 }],
	filter_options: {
		event_types: [{ id: 'sourcing', name: 'Sourcing interview' }],
		hosts: [{ id: 'alex', name: 'Alex' }],
		teams: [{ id: 'team-a', name: 'Team A' }]
	}
};

const categoryPath = '/v1/event-type-categories';

function mockRequests(loadReport: (params: URLSearchParams) => DashboardReport | Promise<DashboardReport> = () => report) {
	vi.mocked(api.get).mockImplementation(async <T>(path: string): Promise<T> => {
		if (path === categoryPath) return { items: [{ id: 'csm', name: 'CSM bookings' }] } as T;
		if (path.startsWith(`${REPORT_ENDPOINT}?`)) return await loadReport(new URL(path, location.origin).searchParams) as T;
		throw new Error(`Unexpected GET ${path}`);
	});
}

beforeEach(async () => {
	vi.resetAllMocks();
	localStorage.removeItem(`${PREFERENCES_KEY}.default`);
	await setLocale('en');
	mockRequests();
});

afterEach(() => {
	vi.restoreAllMocks();
	cleanup();
});

describe('booking analytics', () => {
	test('defaults to all events and shows invite acceptance and reporting drilldowns', async () => {
		const page = await render(Dashboard);
		await expect.element(page.getByRole('region', { name: 'Created events', exact: true })).toHaveTextContent('32');
		await expect.element(page.getByRole('region', { name: 'Accepted invitations', exact: true })).toHaveTextContent('12');
		await expect.element(page.getByRole('region', { name: 'Rescheduled events' })).toHaveTextContent('Reschedule tracking began');
		await expect.element(page.getByRole('region', { name: 'Invitee countries' })).toHaveTextContent('United States');
		const reportCall = vi.mocked(api.get).mock.calls.find(([path]) => path.startsWith(REPORT_ENDPOINT))?.[0];
		expect(reportCall).toBe(reportPath(presetRange(30, 'UTC'), 'UTC', emptyFilters()));

		await page.getByRole('button', { name: 'Monday · 7 completed events' }).click();
		await expect.element(page.getByRole('region', { name: 'Popular times' })).toHaveTextContent('10:00 AM');
		await expect.element(page.getByText('Engineer', { exact: true })).not.toBeInTheDocument();
		await page.getByText('Preferred role').click();
		await expect.element(page.getByText('Engineer', { exact: true })).toBeVisible();
		await page.getByText('View daily totals', { exact: true }).click();
		await expect.element(page.getByRole('region', { name: 'Completed events trend' }).getByRole('table')).toBeVisible();
	});

	test('exports event and user CSV with the date and applied filters', async () => {
		mockRequests((params) => ({
			...report,
			metrics: { ...report.metrics, created: { count: params.has('category_id', 'csm') ? 6 : 32, previous: 2 } }
		}));
		const nativeFetch = window.fetch.bind(window);
		const csvFetch = vi.spyOn(window, 'fetch').mockImplementation((input, init) => {
			if (typeof input === 'string' && input.startsWith(`${REPORT_ENDPOINT}/export?`)) {
				return Promise.resolve(new Response('name,count\nExample,6', { headers: { 'Content-Type': 'text/csv' } }));
			}
			return nativeFetch(input, init);
		});
		const linkClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
		const page = await render(Dashboard);
		await expect.element(page.getByRole('region', { name: 'Created events' })).toBeVisible();

		await page.getByRole('button', { name: 'Date range' }).click();
		await page.getByRole('button', { name: 'Custom range' }).click();
		await page.getByLabelText('Start date').fill('2026-12-01');
		await page.getByLabelText('End date').fill('2026-11-30');
		await page.getByRole('button', { name: 'Apply' }).click();
		await expect.element(page.getByRole('alert')).toHaveTextContent('Enter a date range');
		await page.getByLabelText('Start date').fill('2026-11-15');
		await page.getByRole('button', { name: 'Apply' }).click();
		await page.getByRole('button', { name: 'Filters' }).click();
		await page.getByRole('checkbox', { name: 'CSM bookings' }).click();
		await page.getByRole('checkbox', { name: 'Sourcing interview' }).click();
		await page.getByRole('checkbox', { name: 'Team A' }).click();
		await page.getByRole('button', { name: 'Apply' }).click();
		await expect.element(page.getByRole('region', { name: 'Created events' }).getByText('6', { exact: true })).toBeVisible();
		await expect.element(page.getByText('CSM bookings', { exact: true })).toBeVisible();
		await expect.element(page.getByRole('button', { name: 'Export' })).toBeEnabled();

		const range = { from: '2026-11-15', to: '2026-11-30' };
		const filters = { ...emptyFilters(), category_id: ['csm'], event_type_id: ['sourcing'], team_id: ['team-a'] };
		for (const [scope, label] of [['events', 'Event data CSV'], ['users', 'User data CSV']] as const) {
			await page.getByRole('button', { name: 'Export' }).click();
			await page.getByRole('button', { name: label }).click();
			await expect.poll(() => csvFetch.mock.calls).toContainEqual([
				reportPath(range, 'UTC', filters, scope), { credentials: 'same-origin' }
			]);
		}
		await expect.poll(() => linkClick.mock.calls.length).toBe(2);
	});

	test('opens PDF printing for the current filtered dashboard layout', async () => {
		localStorage.setItem(`${PREFERENCES_KEY}.default`, '["popularTimes"]');
		mockRequests((params) => ({
			...report,
			metrics: {
				...report.metrics,
				created: { count: params.has('category_id', 'csm') ? 6 : 32, previous: 2 }
			}
		}));
		const print = vi.spyOn(window, 'print').mockImplementation(() => {});
		const page = await render(Dashboard);
		await page.getByRole('button', { name: 'Filters' }).click();
		await page.getByRole('checkbox', { name: 'CSM bookings' }).click();
		await page.getByRole('button', { name: 'Apply' }).click();
		const created = page.getByRole('region', { name: 'Created events' });
		await expect.element(created.getByText('6', { exact: true })).toBeVisible();

		await page.getByRole('button', { name: 'Export' }).click();
		await page.getByRole('button', { name: 'Dashboard PDF' }).click();
		await expect.poll(() => print.mock.calls.length).toBe(1);
		await expect.element(page.getByRole('button', { name: 'Dashboard PDF' })).not.toBeInTheDocument();
		await expect.element(page.getByRole('button', { name: 'Remove filter CSM bookings' })).toBeVisible();
		await expect.element(page.getByRole('region', { name: 'Completed events trend' })).toBeVisible();
		await expect.element(page.getByRole('region', { name: 'Popular times' })).not.toBeInTheDocument();
	});

	test('persists chart visibility and restores the default layout', async () => {
		const page = await render(Dashboard);
		await page.getByRole('button', { name: 'Customize' }).click();
		await page.getByRole('checkbox', { name: 'Popular times' }).click();
		await page.getByRole('button', { name: 'Save', exact: true }).click();
		await expect.element(page.getByRole('region', { name: 'Popular times' })).not.toBeInTheDocument();
		expect(localStorage.getItem(`${PREFERENCES_KEY}.default`)).toBe('["popularTimes"]');

		await page.unmount();
		const revisited = await render(Dashboard);
		await expect.element(revisited.getByRole('region', { name: 'Created events' })).toBeVisible();
		await expect.element(revisited.getByRole('region', { name: 'Popular times' })).not.toBeInTheDocument();
		await revisited.getByRole('button', { name: 'Customize' }).click();
		await revisited.getByRole('button', { name: 'Restore defaults' }).click();
		await revisited.getByRole('button', { name: 'Save', exact: true }).click();
		await expect.element(revisited.getByRole('region', { name: 'Popular times' })).toBeVisible();
	});

	test('shows the nearest date and completed count as the pointer moves across the trend', async () => {
		const page = await render(Dashboard);
		const trend = page.getByRole('region', { name: 'Completed events trend' });
		const tooltip = browserPage.getByRole('tooltip');
		await expect.element(trend).toBeVisible();
		const canvas = trend.element().querySelector('canvas');
		if (!canvas) throw new Error('Completed events trend canvas is missing');
		const plot = browserPage.elementLocator(canvas);
		await expect.element(tooltip).not.toBeInTheDocument();
		const plotBounds = canvas.getBoundingClientRect();
		const plotMidpoint = plotBounds.left + plotBounds.width / 2;

		await plot.hover({ position: { x: 4, y: 80 } });
		await expect.element(tooltip.getByText('Nov 1, 2026', { exact: true })).toBeVisible();
		await expect.element(tooltip.getByText('2', { exact: true })).toBeVisible();
		await expect.poll(() => tooltip.element().getBoundingClientRect().right).toBeLessThan(plotMidpoint);

		await plot.hover({ position: { x: canvas.clientWidth - 4, y: 80 } });
		await expect.element(tooltip.getByText('Nov 2, 2026', { exact: true })).toBeVisible();
		await expect.element(tooltip.getByText('3', { exact: true })).toBeVisible();
		await expect.poll(() => tooltip.element().getBoundingClientRect().left).toBeGreaterThan(plotMidpoint);

		await trend.getByRole('heading').hover();
		await expect.element(tooltip).not.toBeInTheDocument();
	});

	test('shows labels and values for weekday and horizontal bars', async () => {
		const page = await render(Dashboard);
		const times = page.getByRole('region', { name: 'Popular times' });
		const monday = times.getByRole('button', { name: /Monday.*7 completed events/ });
		const tooltip = browserPage.getByRole('tooltip');

		await monday.hover();
		await expect.element(tooltip.getByText('Monday', { exact: true })).toBeVisible();
		await expect.element(tooltip.getByText('7', { exact: true })).toBeVisible();
		await monday.click();
		await times.getByRole('listitem').hover();
		await expect.element(tooltip.getByText('10:00 AM', { exact: true })).toBeVisible();
		await expect.element(tooltip.getByText('7', { exact: true })).toBeVisible();

		await page.getByRole('region', { name: 'Events by duration' }).getByRole('listitem').hover();
		await expect.element(tooltip.getByText('30 min', { exact: true })).toBeVisible();
		await expect.element(tooltip.getByText('18', { exact: true })).toBeVisible();
	});

	test('keeps the latest date range when an older response arrives late', async () => {
		const initial = Promise.withResolvers<DashboardReport>();
		mockRequests((params) => {
			const range = { from: params.get('from') ?? '', to: params.get('to') ?? '' };
			return rangeLength(range) === 30 ? initial.promise : {
				...report,
				metrics: { ...report.metrics, created: { count: 7, previous: 6 } }
			};
		});

		const page = await render(Dashboard);
		await page.getByRole('button', { name: 'Date range' }).click();
		await page.getByRole('button', { name: 'Last 7 days', exact: true }).click();
		await expect.element(page.getByRole('region', { name: 'Created events' }).getByText('7', { exact: true })).toBeVisible();
		const initialSignal = vi.mocked(api.get).mock.calls.find(([path]) => path.startsWith(REPORT_ENDPOINT))?.[1];
		expect(initialSignal?.aborted).toBe(true);
		initial.resolve(report);
		await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
		await expect.element(page.getByRole('region', { name: 'Created events' }).getByText('7', { exact: true })).toBeVisible();
	});

	test('keeps charts open during a failed refresh, then accepts a retry', async () => {
		const refresh = Promise.withResolvers<DashboardReport>();
		let attempts = 0;
		mockRequests(() => {
			attempts++;
			if (attempts === 2) return refresh.promise;
			return {
				...report,
				metrics: { ...report.metrics, created: { count: attempts === 1 ? 32 : 21, previous: 2 } }
			};
		});
		const page = await render(Dashboard);
		const trend = page.getByRole('region', { name: 'Completed events trend' });
		await trend.getByText('View daily totals', { exact: true }).click();
		const table = trend.getByRole('table');
		await expect.element(table).toBeVisible();

		await page.getByRole('button', { name: 'Date range' }).click();
		await page.getByRole('button', { name: 'Last 30 days', exact: true }).click();
		expect(attempts).toBe(1);

		await page.getByRole('button', { name: 'Date range' }).click();
		await page.getByRole('button', { name: 'Last 7 days', exact: true }).click();
		await expect.element(page.getByRole('status')).toHaveTextContent('Updating report');
		await expect.element(table).toBeVisible();
		await expect.element(page.getByRole('button', { name: 'Export' })).toBeDisabled();

		refresh.reject(new Error('Network error'));
		await expect.element(page.getByRole('alert')).toHaveTextContent('Showing the previous report.');
		await expect.element(table).toBeVisible();
		await page.getByRole('button', { name: 'Try again' }).click();
		await expect.element(page.getByRole('region', { name: 'Created events' }).getByText('21', { exact: true })).toBeVisible();
		await expect.element(table).toBeVisible();
		await expect.element(page.getByRole('button', { name: 'Export' })).toBeEnabled();
	});

	test('finds options across filter groups and removes an applied filter directly', async () => {
		const page = await render(Dashboard);
		await page.getByRole('button', { name: 'Filters' }).click();
		const search = page.getByRole('searchbox', { name: 'Search filter options' });
		await search.fill('nothing matches');
		await expect.element(page.getByText('No results.')).toBeVisible();
		await search.fill('csM');
		await expect.element(page.getByRole('checkbox', { name: 'Team A' })).not.toBeInTheDocument();
		await page.getByRole('checkbox', { name: 'CSM bookings' }).click();
		await search.fill('team a');
		await page.getByRole('checkbox', { name: 'Team A' }).click();
		await page.getByRole('button', { name: 'Apply' }).click();

		await page.getByRole('button', { name: 'Remove filter CSM bookings' }).click();
		await expect.element(page.getByRole('button', { name: 'Remove filter CSM bookings' })).not.toBeInTheDocument();
		await expect.element(page.getByRole('button', { name: 'Remove filter Team A' })).toBeVisible();
		const lastRequest = vi.mocked(api.get).mock.calls.filter(([path]) => path.startsWith(REPORT_ENDPOINT)).at(-1)?.[0];
		const activeParams = new URL(lastRequest ?? '', location.origin).searchParams;
		expect(activeParams.has('category_id')).toBe(false);
		expect(activeParams.get('team_id')).toBe('team-a');
	});

	test('makes metric definitions available through an explicit control', async () => {
		const page = await render(Dashboard);
		await page.getByRole('button', { name: 'About Canceled events' }).click();
		await expect.element(page.getByRole('dialog', { name: 'Canceled events' })).toHaveTextContent(
			'Canceled events originally scheduled during the selected dates.'
		);
	});

	test('keeps reports and filter actions within a small viewport with long labels', async () => {
		const longLabel = 'VeryLongDashboardLabel'.repeat(12);
		mockRequests(() => ({
			...report,
			event_types: [{ id: 'long', name: longLabel, count: 13 }],
			hosts_most: [{ id: 'long', name: longLabel, count: 14 }],
			filter_options: {
				...report.filter_options,
				event_types: [{ id: 'long', name: longLabel }]
			}
		}));
		const { innerWidth, innerHeight } = window;
		await browserPage.viewport(320, 520);
		try {
			const page = await render(Dashboard);
			await expect.element(page.getByRole('region', { name: 'Popular event types' })).toHaveTextContent(longLabel);
			expect(document.documentElement.scrollWidth).toBe(window.innerWidth);
			const rescheduled = page.getByRole('region', { name: 'Rescheduled events' });
			const label = rescheduled.getByRole('heading').element().getBoundingClientRect();
			const definition = rescheduled.getByRole('button', { name: 'About Rescheduled events' }).element().getBoundingClientRect();
			expect(definition.top).toBeGreaterThanOrEqual(label.bottom);
			const dateLabel = page.getByRole('button', { name: /Date range/ }).element().querySelector('span');
			expect(dateLabel).not.toBeNull();
			expect(dateLabel?.scrollWidth).toBe(dateLabel?.clientWidth);

			await page.getByRole('button', { name: 'Filters' }).click();
			const dialog = page.getByRole('dialog', { name: 'Filters' });
			const apply = dialog.getByRole('button', { name: 'Apply' });
			await expect.element(apply).toBeVisible();
			expect(apply.element().getBoundingClientRect().bottom).toBeLessThanOrEqual(window.innerHeight);
			expect(document.documentElement.scrollWidth).toBe(window.innerWidth);
		} finally {
			await browserPage.viewport(innerWidth, innerHeight);
		}
	});
});

test('counts inclusive local calendar days across daylight saving changes', () => {
	const now = new Date('2026-03-29T23:00:00Z');
	const range = presetRange(7, 'Europe/Zagreb', now);
	expect(range).toEqual({ from: '2026-03-24', to: '2026-03-30' });
	expect(rangeLength(range)).toBe(7);
});
