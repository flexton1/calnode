export type Count = { count: number };
export type Option = { id: string; name: string };
export type NamedCount = Option & Count;
export type Metric = Count & { previous: number };
export type TrendPoint = Count & { date: string };
export type Hour = Count & { hour: number };
export type Weekday = Count & { day: number; hours: Hour[] };
export type Question = Count & {
	id: string;
	label: string;
	event_type_id: string;
	event_type_name: string;
	type: string;
	answers: (Count & { value: string })[];
};

export const metricKeys = ['created', 'completed', 'rescheduled', 'canceled', 'accepted'] as const;
export type MetricKey = typeof metricKeys[number];

export const filterKeys = ['category_id', 'event_type_id', 'host_id', 'team_id'] as const;
export type FilterKey = typeof filterKeys[number];
export type Filters = Record<FilterKey, string[]>;

export const panelKeys = [
	'completedTrend', 'durations', 'popularEvents', 'popularTimes', 'rsvp',
	'countries', 'questions', 'hostsMost', 'hostsLeast'
] as const;
export type PanelKey = typeof panelKeys[number];

export type DateRange = { from: string; to: string };
export type DashboardReport = DateRange & {
	prior_from: string;
	prior_to: string;
	timezone: string;
	reschedule_tracking_since: string;
	metrics: Record<MetricKey, Metric>;
	completed_trend: TrendPoint[];
	durations: (Count & { minutes: number })[];
	event_types: NamedCount[];
	weekdays: Weekday[];
	rsvp: (Count & { status: string })[];
	countries: (Count & { code: string })[];
	questions: Question[];
	hosts_most: NamedCount[];
	hosts_least: NamedCount[];
	filter_options: { event_types: Option[]; hosts: Option[]; teams: Option[] };
};

export const REPORT_ENDPOINT = '/v1/analytics/dashboard';
export const PREFERENCES_KEY = 'calnode.dashboard.panels';

export function emptyFilters(): Filters {
	return { category_id: [], event_type_id: [], host_id: [], team_id: [] };
}

export function dateInTimezone(date: Date, timezone: string): string {
	const parts = new Intl.DateTimeFormat('en', {
		timeZone: timezone,
		year: 'numeric',
		month: '2-digit',
		day: '2-digit'
	}).formatToParts(date);
	const part = (type: string) => parts.find((entry) => entry.type === type)?.value;
	return `${part('year')}-${part('month')}-${part('day')}`;
}

export function dateFromIso(date: string): Date {
	return new Date(`${date}T00:00:00Z`);
}

export function presetRange(days: number, timezone: string, now = new Date()): DateRange {
	const to = dateInTimezone(now, timezone);
	const first = dateFromIso(to);
	first.setUTCDate(first.getUTCDate() - days + 1);
	return { from: first.toISOString().slice(0, 10), to };
}

export function rangeLength({ from, to }: DateRange): number {
	return (dateFromIso(to).getTime() - dateFromIso(from).getTime()) / 86_400_000 + 1;
}

export function reportPath(range: DateRange, timezone: string, filters: Filters, scope?: 'events' | 'users'): string {
	const query = new URLSearchParams({ ...range, timezone });
	for (const key of filterKeys) {
		for (const value of [...filters[key]].sort()) query.append(key, value);
	}
	if (scope) query.set('scope', scope);
	return `${REPORT_ENDPOINT}${scope ? '/export' : ''}?${query}`;
}

export function isPanelKey(value: unknown): value is PanelKey {
	return panelKeys.some((key) => key === value);
}

export function chartScale(counts: number[]): { ceiling: number; levels: number[] } {
	const max = Math.max(1, ...counts);
	const magnitude = 10 ** Math.floor(Math.log10(max / 4));
	const step = Math.max(1, Math.ceil(max / 4 / magnitude) * magnitude);
	return { ceiling: step * 4, levels: [4, 3, 2, 1, 0].map((level) => level * step) };
}
