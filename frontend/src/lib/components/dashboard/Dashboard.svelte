<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { get } from 'svelte/store';
	import {
		ArrowDownRight, ArrowUpRight, CalendarDays, ChevronDown, Download,
		Info, ListFilter, SlidersHorizontal, X
	} from '@lucide/svelte';
	import { api } from '$lib/api';
	import { locale, t } from '$lib/i18n';
	import { prefs } from '$lib/prefs';
	import { currentUser } from '$lib/stores';
	import { Button, buttonVariants } from '$lib/components/ui/button';
	import * as Dialog from '$lib/components/ui/dialog';
	import { Input } from '$lib/components/ui/input';
	import * as Popover from '$lib/components/ui/popover';
	import * as Tooltip from '$lib/components/ui/tooltip';
	import CompletedTrend from './CompletedTrend.svelte';
	import HorizontalBars from './HorizontalBars.svelte';
	import Panel from './Panel.svelte';
	import PopularTimes from './PopularTimes.svelte';
	import {
		dateFromIso, emptyFilters, filterKeys, isPanelKey, metricKeys, panelKeys, presetRange,
		PREFERENCES_KEY, rangeLength, reportPath,
		type DashboardReport, type DateRange, type FilterKey, type Filters, type NamedCount,
		type Option, type PanelKey
	} from './report';

	const timezone = get(prefs).timezone || 'UTC';
	const preferencesKey = `${PREFERENCES_KEY}.${get(currentUser)?.id ?? 'default'}`;
	const maxRangeDays = 366;
	const datePresets = [7, 30, 60, 90] as const;

	let preset = $state<number | null>(30);
	let range = $state(presetRange(30, timezone));
	let customRange: DateRange = $state({ from: '', to: '' });
	let dateError = $state(false);
	let datesOpen = $state(false);
	let showCustomDates = $state(false);

	let filters = $state(emptyFilters());
	let draftFilters = $state(emptyFilters());
	let filterSearch = $state('');
	let filtersOpen = $state(false);
	let filtersButton = $state<HTMLButtonElement | null>(null);
	let categories = $state<Option[]>([]);
	let categoriesLoading = $state(true);
	let categoryError = $state(false);
	const filterCount = $derived(filterKeys.reduce((sum, key) => sum + filters[key].length, 0));

	let hiddenPanels = $state<PanelKey[]>([]);
	let draftHidden = $state<PanelKey[]>([]);
	let customizeOpen = $state(false);
	let exportOpen = $state(false);
	let exporting = $state(false);
	let exportError = $state(false);

	let report = $state<DashboardReport | null>(null);
	let loading = $state(true);
	let loadError = $state(false);
	let reportRequest: AbortController | null = null;
	let requestedPath: string | null = null;
	let active = true;
	const openQuestions = new SvelteSet<string>();

	const number = $derived(new Intl.NumberFormat($locale));
	const percent = $derived(new Intl.NumberFormat($locale, {
		style: 'percent', maximumFractionDigits: 1, signDisplay: 'exceptZero'
	}));
	const signedNumber = $derived(new Intl.NumberFormat($locale, { signDisplay: 'exceptZero' }));
	const dates = $derived(new Intl.DateTimeFormat($locale, {
		year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC'
	}));
	const regionNames = $derived(new Intl.DisplayNames($locale, { type: 'region' }));
	const visibleRange = $derived(report ?? range);
	const rangeLabel = $derived(dates.formatRange(dateFromIso(visibleRange.from), dateFromIso(visibleRange.to)));
	const dateSelection = $derived(preset === null ? $t('analytics.customRange') : $t('analytics.lastDays', { days: preset }));
	const priorLabel = $derived(report ? dates.formatRange(dateFromIso(report.prior_from), dateFromIso(report.prior_to)) : '');
	const options = $derived<Record<FilterKey, Option[]>>({
		category_id: [...categories, { id: 'uncategorized', name: $t('analytics.uncategorized') }],
		event_type_id: report?.filter_options?.event_types ?? [],
		host_id: report?.filter_options?.hosts ?? [],
		team_id: report?.filter_options?.teams ?? []
	});
	const searchTerm = $derived(filterSearch.trim().toLocaleLowerCase($locale));
	const filterGroups = $derived(filterKeys.map((key) => ({
		key,
		items: searchTerm
			? options[key].filter(({ name }) => name.toLocaleLowerCase($locale).includes(searchTerm))
			: options[key],
		loading: key === 'category_id' ? categoriesLoading : !report && loading,
		failed: key === 'category_id' ? categoryError : !report && loadError
	})).filter(({ items, loading, failed }) => !searchTerm || items.length > 0 || loading || failed));

	onMount(() => {
		try {
			const saved: unknown = JSON.parse(localStorage.getItem(preferencesKey) ?? 'null');
			if (Array.isArray(saved)) hiddenPanels = saved.filter(isPanelKey);
		} catch {
			// Use the default layout when browser storage is unavailable.
		}
		void loadReport();
		void loadCategories();
		return () => {
			active = false;
			reportRequest?.abort();
		};
	});

	async function loadReport() {
		const path = reportPath(range, timezone, filters);
		if (path === requestedPath && !loadError) return;
		requestedPath = path;
		reportRequest?.abort();
		const request = new AbortController();
		reportRequest = request;
		loading = true;
		loadError = false;
		exportError = false;
		try {
			const result = await api.get<DashboardReport>(path, request.signal);
			if (!request.signal.aborted) report = result;
		} catch {
			if (!request.signal.aborted) loadError = true;
		} finally {
			if (!request.signal.aborted) {
				loading = false;
				reportRequest = null;
			}
		}
	}

	async function loadCategories() {
		categoriesLoading = true;
		categoryError = false;
		try {
			const result = await api.get<{ items: Option[] }>('/v1/event-type-categories');
			if (active) categories = result.items ?? [];
		} catch {
			if (active) categoryError = true;
		} finally {
			if (active) categoriesLoading = false;
		}
	}

	function selectPreset(days: number) {
		preset = days;
		range = presetRange(days, timezone);
		datesOpen = false;
		void loadReport();
	}

	function selectCustomRange() {
		const length = rangeLength(customRange);
		dateError = !Number.isFinite(length) || length < 1 || length > maxRangeDays;
		if (dateError) return;
		preset = null;
		range = { ...customRange };
		datesOpen = false;
		void loadReport();
	}

	function toggleFilter(key: FilterKey, id: string, on: boolean) {
		const selected = new Set(draftFilters[key]);
		if (on) selected.add(id);
		else selected.delete(id);
		draftFilters[key] = Array.from(selected);
	}

	function applyFilters(next: Filters) {
		filters = next;
		filtersOpen = false;
		void loadReport();
	}

	function removeFilter(key: FilterKey, id: string) {
		applyFilters({ ...filters, [key]: filters[key].filter((value) => value !== id) });
		filtersButton?.focus();
	}

	function saveCustomization() {
		hiddenPanels = draftHidden.map((key) => key);
		try {
			localStorage.setItem(preferencesKey, JSON.stringify(hiddenPanels));
		} catch {
			// The current session still uses the selected layout.
		}
		customizeOpen = false;
	}

	async function exportCsv(scope: 'events' | 'users') {
		const exportRange = { ...range };
		exportOpen = false;
		exporting = true;
		exportError = false;
		try {
			const response = await fetch(reportPath(exportRange, timezone, filters, scope), { credentials: 'same-origin' });
			if (!response.ok || !response.headers.get('Content-Type')?.includes('text/csv')) {
				throw new Error('CSV export failed');
			}
			const url = URL.createObjectURL(await response.blob());
			const link = document.createElement('a');
			link.href = url;
			link.download = `calnode-${scope}-${exportRange.from}-to-${exportRange.to}.csv`;
			document.body.append(link);
			link.click();
			link.remove();
			setTimeout(() => URL.revokeObjectURL(url), 5000);
		} catch {
			if (active) exportError = true;
		} finally {
			if (active) exporting = false;
		}
	}

	async function exportPdf() {
		exportOpen = false;
		exportError = false;
		await tick();
		if (!active) return;
		try {
			window.print();
		} catch {
			exportError = true;
		}
	}

	function visible(key: PanelKey): boolean {
		return !hiddenPanels.includes(key);
	}

	function nameCounts(items: NamedCount[]) {
		return items.map((item) => ({ id: item.id, label: item.name, count: item.count }));
	}
</script>

{#snippet panel(key: PanelKey, children: import('svelte').Snippet, className = '')}
	{#if visible(key)}
		<Panel title={$t(`analytics.panels.${key}`)} description={$t(`analytics.panelHints.${key}`)} class={`print:break-inside-avoid ${className}`}>
			{@render children()}
		</Panel>
	{/if}
{/snippet}

<Tooltip.Provider>
<div class="analytics" data-dashboard-print>
	<div class="flex flex-wrap items-start justify-between gap-x-6 gap-y-4">
		<div>
			<h2 class="text-lg font-semibold tracking-tight">{$t('analytics.title')}</h2>
			<p class="mt-0.5 text-xs text-muted-foreground">{rangeLabel} · {$t('analytics.timezone', { timezone })}</p>
		</div>
		<div class="grid w-full grid-cols-2 gap-2 sm:flex sm:w-auto sm:flex-wrap print:hidden">
			<Popover.Root bind:open={datesOpen} onOpenChange={(open) => {
				if (!open) return;
				showCustomDates = preset === null;
				customRange = { ...range };
				dateError = false;
			}}>
				<Popover.Trigger
					class={buttonVariants({ variant: 'outline', class: 'h-auto min-h-8 min-w-0 py-1 sm:h-8 sm:py-0' })}
					aria-label={[$t('analytics.dateRange'), dateSelection].join(', ')}
				>
					<CalendarDays aria-hidden="true" />
					<span class="min-w-0 text-left leading-tight whitespace-normal sm:truncate">{dateSelection}</span>
					<ChevronDown class="hidden size-3.5 text-muted-foreground min-[380px]:block" aria-hidden="true" />
				</Popover.Trigger>
				<Popover.Content align="start" aria-label={$t('analytics.dateRange')} class="w-64">
					<div class="-m-2 grid gap-0.5">
						{#each datePresets as days (days)}
							<Button variant="ghost" class="justify-start" aria-pressed={preset === days} onclick={() => selectPreset(days)}>
								{$t('analytics.lastDays', { days })}
							</Button>
						{/each}
						<Button variant="ghost" class="justify-start" aria-expanded={showCustomDates} onclick={() => { showCustomDates = !showCustomDates; }}>
							{$t('analytics.customRange')}
						</Button>
					</div>
					{#if showCustomDates}
						<form class="mt-4 space-y-3 border-t pt-3" onsubmit={(event) => { event.preventDefault(); selectCustomRange(); }}>
							<label class="block space-y-1 text-xs">
								<span>{$t('analytics.from')}</span>
								<Input type="date" bind:value={customRange.from} required />
							</label>
							<label class="block space-y-1 text-xs">
								<span>{$t('analytics.to')}</span>
								<Input type="date" bind:value={customRange.to} required />
							</label>
							{#if dateError}
								<p role="alert" class="text-xs text-destructive">{$t('analytics.invalidRange', { days: maxRangeDays })}</p>
							{/if}
							<Button type="submit" class="w-full">{$t('analytics.apply')}</Button>
						</form>
					{/if}
				</Popover.Content>
			</Popover.Root>

			<Dialog.Root bind:open={filtersOpen} onOpenChange={(open) => {
				if (!open) return;
				draftFilters = $state.snapshot(filters);
				filterSearch = '';
			}}>
				<Dialog.Trigger bind:ref={filtersButton} class={buttonVariants({ variant: 'outline' })}>
					<ListFilter aria-hidden="true" />
					{$t('analytics.filters')}
					{#if filterCount}
						<span class="rounded-full bg-primary px-1.5 text-xs text-primary-foreground tabular-nums">{filterCount}</span>
					{/if}
				</Dialog.Trigger>
				<Dialog.Content class="max-h-[90dvh] w-[calc(100%-1rem)] grid-rows-[auto_auto_minmax(0,1fr)_auto] rounded-xl p-4 sm:p-6">
					<Dialog.Header>
						<Dialog.Title>{$t('analytics.filters')}</Dialog.Title>
						<Dialog.Description>{$t('analytics.filterDescription')}</Dialog.Description>
					</Dialog.Header>
					<Input
						type="search"
						aria-label={$t('analytics.searchFilters')}
						placeholder={$t('analytics.searchFilters')}
						bind:value={filterSearch}
					/>
					<div class="-mx-1 grid min-h-0 gap-4 overflow-auto px-1 sm:grid-cols-2">
						{#each filterGroups as group (group.key)}
							<fieldset class="min-w-0 rounded-lg border px-3 pb-2">
								<legend class="px-1 text-sm font-medium">{$t(`analytics.${group.key}`)}</legend>
								{#if group.failed}
									<p role="alert" class="text-xs text-destructive">
										{group.key === 'category_id' ? $t('analytics.categoryError') : $t('analytics.loadError')}
									</p>
									{#if group.key === 'category_id'}
										<Button variant="ghost" size="sm" onclick={loadCategories}>{$t('analytics.retry')}</Button>
									{/if}
								{:else if group.loading}
									<p class="mt-1 text-xs text-muted-foreground">{$t('common.loading')}</p>
								{/if}
								{#if group.items.length}
									<div class="py-1 sm:max-h-40 sm:overflow-auto">
										{#each group.items as option (option.id)}
											<label class="flex cursor-pointer items-start gap-2 rounded px-1 py-1.5 text-sm hover:bg-muted">
												<input type="checkbox" class="mt-0.5 size-4 shrink-0 accent-primary"
													checked={draftFilters[group.key].includes(option.id)}
													onchange={(event) => toggleFilter(group.key, option.id, event.currentTarget.checked)} />
												<span class="min-w-0 wrap-anywhere">{option.name}</span>
											</label>
										{/each}
									</div>
								{:else if !group.loading && !group.failed}
									<p class="mt-1 text-xs text-muted-foreground">{$t('analytics.optionsEmpty')}</p>
								{/if}
							</fieldset>
						{:else}
							<p class="text-sm text-muted-foreground sm:col-span-2">{$t('common.noResults')}</p>
						{/each}
					</div>
					<Dialog.Footer class="gap-2 sm:space-x-0">
						<Button variant="outline" onclick={() => applyFilters(emptyFilters())}>{$t('common.clearFilters')}</Button>
						<Button onclick={() => applyFilters(draftFilters)}>{$t('analytics.apply')}</Button>
					</Dialog.Footer>
				</Dialog.Content>
			</Dialog.Root>

			<Dialog.Root bind:open={customizeOpen} onOpenChange={(open) => {
				if (open) draftHidden = [...hiddenPanels];
			}}>
				<Dialog.Trigger class={buttonVariants({ variant: 'outline' })}>
					<SlidersHorizontal aria-hidden="true" />
					{$t('analytics.customize')}
				</Dialog.Trigger>
				<Dialog.Content class="w-[calc(100%-1rem)] rounded-xl p-4 sm:p-6">
					<Dialog.Header>
						<Dialog.Title>{$t('analytics.customize')}</Dialog.Title>
						<Dialog.Description>{$t('analytics.customizeDescription')}</Dialog.Description>
					</Dialog.Header>
					<div class="grid max-h-[55dvh] gap-1 overflow-auto sm:grid-cols-2">
						{#each panelKeys as key (key)}
							<label class="flex cursor-pointer items-start gap-2 rounded px-2 py-1.5 text-sm hover:bg-muted">
								<input type="checkbox" class="mt-0.5 size-4 shrink-0 accent-primary"
									checked={!draftHidden.includes(key)}
									onchange={(event) => {
										draftHidden = event.currentTarget.checked
											? draftHidden.filter((item) => item !== key)
											: [...draftHidden, key];
									}} />
								{$t(`analytics.panels.${key}`)}
							</label>
						{/each}
					</div>
					<Dialog.Footer class="gap-2 sm:space-x-0">
						<Button variant="outline" onclick={() => { draftHidden = []; }}>{$t('analytics.restoreDefaults')}</Button>
						<Button onclick={saveCustomization}>{$t('common.save')}</Button>
					</Dialog.Footer>
				</Dialog.Content>
			</Dialog.Root>

			<Popover.Root bind:open={exportOpen}>
				<Popover.Trigger class={buttonVariants()} disabled={!report || loading || loadError || exporting}>
					<Download aria-hidden="true" />
					{$t('analytics.export')}
					<ChevronDown class="size-3.5" aria-hidden="true" />
				</Popover.Trigger>
				<Popover.Content align="end" aria-label={$t('analytics.export')} class="w-max min-w-44">
					<div class="-m-2 grid gap-0.5">
						<Button variant="ghost" class="justify-start" onclick={exportPdf}>{$t('analytics.exportPdf')}</Button>
						<Button variant="ghost" class="justify-start" onclick={() => exportCsv('events')}>{$t('analytics.exportEvents')}</Button>
						<Button variant="ghost" class="justify-start" onclick={() => exportCsv('users')}>{$t('analytics.exportUsers')}</Button>
					</div>
				</Popover.Content>
			</Popover.Root>
		</div>
	</div>

	{#if filterCount}
		<div class="mt-3 flex flex-wrap items-center gap-1.5">
			{#each filterKeys as key (key)}
				{#each filters[key] as value (value)}
					{@const option = options[key].find((item) => item.id === value)}
					{#if option}
						<Button
							variant="outline"
							size="xs"
							class="max-w-full rounded-full bg-muted print:h-auto"
							aria-label={$t('analytics.removeFilter', { name: option.name })}
							onclick={() => removeFilter(key, value)}
						>
							<span class="max-w-55 truncate print:max-w-none print:whitespace-normal print:wrap-anywhere">{option.name}</span>
							<X class="print:hidden" aria-hidden="true" />
						</Button>
					{/if}
				{/each}
			{/each}
			<Button variant="ghost" size="xs" class="print:hidden" onclick={() => applyFilters(emptyFilters())}>{$t('common.clearFilters')}</Button>
		</div>
	{/if}

	{#if exportError}
		<p role="alert" class="mt-4 text-sm text-destructive">{$t('analytics.exportError')}</p>
	{/if}

	{#if loading}
		<p role="status" class={report ? 'mt-4 text-xs text-muted-foreground' : 'mt-6 rounded-xl border bg-card px-4 py-6 text-sm text-muted-foreground'}>
			{report ? $t('analytics.updating') : $t('common.loading')}
		</p>
	{:else if loadError}
		<div class="mt-4 flex flex-wrap items-center gap-3 rounded-xl border bg-card p-4">
			<div role="alert" class="text-sm">
				<p class="text-destructive">{$t('analytics.loadError')}</p>
				{#if report}<p class="text-muted-foreground">{$t('analytics.showingPrevious')}</p>{/if}
			</div>
			<Button variant="outline" size="sm" onclick={loadReport}>{$t('analytics.retry')}</Button>
		</div>
	{/if}

	{#if report}
		<div aria-busy={loading} class="mt-6">
			<section aria-label={$t('analytics.eventData')}>
				<h2 class="mb-3 text-sm font-semibold">{$t('analytics.eventData')}</h2>
				<div class="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-5">
					{#each metricKeys as key (key)}
						{@const label = $t(`analytics.metrics.${key}`)}
						{@const metric = report.metrics[key]}
						{@const delta = metric.count - metric.previous}
						{@const trackingSince = report.reschedule_tracking_since}
						{@const rescheduleNote = key === 'rescheduled' && trackingSince && report.prior_from < trackingSince}
						<section aria-label={label} class="min-w-0 rounded-xl border bg-card p-3.5 last:col-span-2 sm:p-4 xl:last:col-span-1 print:break-inside-avoid">
							<div class="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-1.5 gap-y-4">
								<h3 class="col-span-2 min-h-8 wrap-anywhere text-sm leading-tight font-medium min-[380px]:col-span-1 sm:min-h-0">{label}</h3>
								<p class="col-start-1 row-start-2 self-center font-mono text-2xl leading-none font-semibold tracking-tight tabular-nums sm:text-3xl">
									{number.format(metric.count)}
								</p>
								<Popover.Root>
									<Popover.Trigger
										class={buttonVariants({ variant: 'ghost', size: 'icon-sm', class: 'col-start-2 row-start-2 -mr-1.5 self-center text-muted-foreground min-[380px]:row-start-1 min-[380px]:-mt-1 min-[380px]:self-start print:hidden' })}
										aria-label={$t('analytics.metricDefinition', { metric: label })}
									>
										<Info class="size-4" aria-hidden="true" />
									</Popover.Trigger>
									<Popover.Content align="end" aria-label={label} class="w-64 p-3 text-sm">
										{$t(`analytics.metricHints.${key}`)}
									</Popover.Content>
								</Popover.Root>
							</div>
							{#if rescheduleNote}
								<p class="mt-3 text-xs text-muted-foreground">{$t('analytics.rescheduleHistory', { date: dates.format(dateFromIso(trackingSince)) })}</p>
							{:else}
								<p class="mt-3 flex flex-wrap items-center gap-x-1 text-xs font-medium tabular-nums">
									{#if delta > 0}
										<ArrowUpRight class="size-3.5 text-muted-foreground" aria-hidden="true" />
									{:else if delta < 0}
										<ArrowDownRight class="size-3.5 text-muted-foreground" aria-hidden="true" />
									{/if}
									{signedNumber.format(delta)}
									{#if metric.previous > 0}
										<span>({percent.format(delta / metric.previous)})</span>
									{:else if delta !== 0}
										<span class="font-normal text-muted-foreground">{$t('analytics.noPrior')}</span>
									{/if}
								</p>
								<p class="mt-1 text-xs text-muted-foreground">{$t('analytics.priorRange', { range: priorLabel })}</p>
							{/if}
						</section>
					{/each}
				</div>

				<div class="mt-4 grid items-start gap-4 lg:grid-cols-2 print:block print:space-y-4">
					{#snippet trend()}
						<CompletedTrend points={report?.completed_trend ?? []} />
					{/snippet}
					{@render panel('completedTrend', trend, 'self-stretch')}
					{#snippet times()}
						<PopularTimes weekdays={report?.weekdays ?? []} />
					{/snippet}
					{@render panel('popularTimes', times, 'self-stretch')}
					{#snippet eventTypes()}
						{#if report?.event_types?.length}
							<table class="w-full text-left text-sm">
								<thead class="border-b text-xs text-muted-foreground">
									<tr>
										<th scope="col" class="pb-2 font-medium">{$t('analytics.eventName')}</th>
										<th scope="col" class="pb-2 text-right font-medium">{$t('analytics.count')}</th>
									</tr>
								</thead>
								<tbody class="divide-y">
									{#each report.event_types as event (event.id)}
										<tr>
											<td class="py-2 pr-2 wrap-anywhere">{event.name}</td>
											<td class="py-2 text-right font-medium tabular-nums">{number.format(event.count)}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						{:else}
							<p class="text-sm text-muted-foreground">{$t('analytics.noData')}</p>
						{/if}
					{/snippet}
					{@render panel('popularEvents', eventTypes)}
					{#snippet durations()}
						<HorizontalBars items={(report?.durations ?? []).map((item) => ({
							id: String(item.minutes),
							label: $t('analytics.minuteValue', { count: number.format(item.minutes) }),
							count: item.count
						}))} />
					{/snippet}
					{@render panel('durations', durations)}
					{#snippet rsvp()}
						<HorizontalBars items={(report?.rsvp ?? []).map((item) => ({
							id: item.status,
							label: $t(`analytics.rsvpStatus.${item.status}`),
							count: item.count
						}))} />
					{/snippet}
					{@render panel('rsvp', rsvp)}
					{#snippet countries()}
						<HorizontalBars items={(report?.countries ?? []).map((item) => ({
							id: item.code,
							label: item.code ? regionNames.of(item.code) ?? item.code : $t('analytics.countryUnknown'),
							count: item.count
						}))} />
					{/snippet}
					{@render panel('countries', countries)}
					{#snippet questions()}
						{#if report?.questions?.length}
							<div class="divide-y">
								{#each report.questions as question (`${question.event_type_id}:${question.id}`)}
									{@const questionKey = `${question.event_type_id}:${question.id}`}
									{#snippet questionHeading()}
											<span class="min-w-0 wrap-anywhere font-medium">{question.label}<span class="mt-0.5 block text-xs font-normal text-muted-foreground">{question.event_type_name}</span></span>
											<span class="flex shrink-0 items-center gap-2 text-xs text-muted-foreground tabular-nums">
												{$t('analytics.answerCount', { count: number.format(question.count) })}
												{#if question.answers?.length}
													<ChevronDown class="size-3.5 group-open:rotate-180" aria-hidden="true" />
												{/if}
											</span>
									{/snippet}
									{#if question.answers?.length}
										<details class="group py-2.5 first:pt-0 last:pb-0" open={openQuestions.has(questionKey)}
											ontoggle={(event) => {
												if (event.currentTarget.open) openQuestions.add(questionKey);
												else openQuestions.delete(questionKey);
											}}>
											<summary class="flex cursor-pointer list-none items-center justify-between gap-3 rounded text-sm focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none">
												{@render questionHeading()}
											</summary>
											{#if openQuestions.has(questionKey)}
												<div class="mt-3 rounded-lg bg-background p-3">
													<HorizontalBars items={question.answers.map((answer, index) => ({ id: String(index), label: answer.value, count: answer.count }))} />
												</div>
											{/if}
										</details>
									{:else}
										<div class="flex items-center justify-between gap-3 py-2.5 text-sm first:pt-0 last:pb-0">
											{@render questionHeading()}
										</div>
									{/if}
								{/each}
							</div>
						{:else}
							<p class="text-sm text-muted-foreground">{$t('analytics.questionsNone')}</p>
						{/if}
					{/snippet}
					{@render panel('questions', questions, 'lg:col-span-2')}
				</div>
			</section>

			{#if visible('hostsMost') || visible('hostsLeast')}
				<section aria-label={$t('analytics.userData')} class="mt-7">
					<h2 class="mb-3 text-sm font-semibold">{$t('analytics.userData')}</h2>
					<div class="grid items-start gap-4 lg:grid-cols-2 print:block print:space-y-4">
						{#snippet hostsMost()}
							<HorizontalBars items={nameCounts(report?.hosts_most ?? [])} />
						{/snippet}
						{@render panel('hostsMost', hostsMost)}
						{#snippet hostsLeast()}
							<HorizontalBars items={nameCounts(report?.hosts_least ?? [])} />
						{/snippet}
						{@render panel('hostsLeast', hostsLeast)}
					</div>
				</section>
			{/if}
		</div>
	{/if}
</div>
</Tooltip.Provider>

<style>
	.analytics {
		--analytics-chart: oklch(0.49 0.099 174);
	}
	:global(.dark) .analytics {
		--analytics-chart: oklch(0.75 0.125 174);
	}

	@media print {
		/* Keep the dashboard's ancestor chain so the report can flow across pages. */
		:global(html:has([data-dashboard-print])),
		:global(body:has([data-dashboard-print])),
		:global(body :has([data-dashboard-print])) {
			display: block;
			height: auto;
			min-height: 0;
			max-width: none;
			overflow: visible;
			padding: 0;
			background: white;
		}
		:global(body:has([data-dashboard-print]) > :not([data-dashboard-print], :has([data-dashboard-print]))),
		:global(body :has([data-dashboard-print]) > :not([data-dashboard-print], :has([data-dashboard-print]))) {
			display: none !important;
		}
		.analytics,
		:global(.dark) .analytics {
			--background: #fff;
			--foreground: #18181b;
			--card: var(--background);
			--card-foreground: var(--foreground);
			--muted: #f4f4f5;
			--muted-foreground: #52525b;
			--border: #d4d4d8;
			--analytics-chart: oklch(0.49 0.099 174);
			color: var(--foreground);
			color-scheme: light;
			-webkit-print-color-adjust: exact;
			print-color-adjust: exact;
		}
		.analytics :global(h2),
		.analytics :global(h3) {
			break-after: avoid;
		}
		.analytics :global(tr),
		.analytics :global(li) {
			break-inside: avoid;
		}
		:global(.dark) .analytics :global([data-analytics-trend]) {
			filter: brightness(0.7);
		}
	}
</style>
