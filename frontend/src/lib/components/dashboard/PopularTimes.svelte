<script lang="ts">
	import { locale, t } from '$lib/i18n';
	import { prefs } from '$lib/prefs';
	import * as Tooltip from '$lib/components/ui/tooltip';
	import { chartScale, type Weekday } from './report';
	import ChartTooltip from './ChartTooltip.svelte';
	import HorizontalBars from './HorizontalBars.svelte';

	let { weekdays }: { weekdays: Weekday[] } = $props();
	const chartId = $props.id();
	let selectedDay = $state<number | null>(null);
	const week = $derived(Array.from({ length: 7 }, (_, offset) => {
		const day = ($prefs.week_start + offset) % 7 || 7;
		return weekdays.find((item) => item.day === day) ?? { day, count: 0, hours: [] };
	}));
	const selected = $derived(week.find((item) => item.day === selectedDay));
	const scale = $derived(chartScale(week.map((item) => item.count)));
	const number = $derived(new Intl.NumberFormat($locale));
	const fullDay = $derived(new Intl.DateTimeFormat($locale, { weekday: 'long', timeZone: 'UTC' }));
	const shortDay = $derived(new Intl.DateTimeFormat($locale, { weekday: 'short', timeZone: 'UTC' }));
	const hourLabel = $derived(new Intl.DateTimeFormat($locale, {
		hour: 'numeric',
		minute: '2-digit',
		timeZone: 'UTC',
		hourCycle: $prefs.time_format === '12h' ? 'h12' : 'h23'
	}));
	const exampleDay = (day: number) => new Date(Date.UTC(2026, 0, 4 + day));
</script>

{#if week.every((item) => item.count === 0)}
	<p class="text-sm text-muted-foreground">{$t('analytics.noData')}</p>
{:else}
	<div class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2.5">
		<div class="flex h-[164px] flex-col justify-between py-0.5 text-right text-[11px] leading-none text-muted-foreground tabular-nums" aria-hidden="true">
			{#each scale.levels as level (level)}
				<span>{number.format(level)}</span>
			{/each}
		</div>
		<div class="relative">
			<div class="pointer-events-none absolute inset-x-0 top-0 flex h-[164px] flex-col justify-between" aria-hidden="true">
				{#each scale.levels as level (level)}
					<div class="border-t"></div>
				{/each}
			</div>
			<div class="relative grid grid-cols-7 gap-1 sm:gap-2">
				{#each week as item (item.day)}
					{@const dayDate = exampleDay(item.day)}
					{@const dayLabel = fullDay.format(dayDate)}
					{@const count = number.format(item.count)}
					{@const barId = `${chartId}-bar-${item.day}`}
					<Tooltip.Root>
						<Tooltip.Trigger
							aria-label={$t('analytics.weekdayDetails', { day: dayLabel, count })}
							aria-pressed={selectedDay === item.day}
							onclick={() => { selectedDay = selectedDay === item.day ? null : item.day; }}
							class="group rounded-sm focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
						>
							<span class="relative flex h-[164px] items-end justify-center" aria-hidden="true">
								<span
									id={barId}
									class="w-full max-w-11 rounded-t-sm bg-(--analytics-chart)/70 group-aria-pressed:bg-(--analytics-chart) group-hover:bg-(--analytics-chart)"
									style:height={`${(item.count / scale.ceiling) * 100}%`}
								></span>
							</span>
							<span class="mt-2 block truncate text-[11px] text-muted-foreground group-aria-pressed:text-foreground">{shortDay.format(dayDate)}</span>
						</Tooltip.Trigger>
						<ChartTooltip label={dayLabel} value={count} anchor={`#${barId}`} />
					</Tooltip.Root>
				{/each}
			</div>
		</div>
	</div>
	{#if selected}
		<div class="mt-4 border-t pt-4">
			<h4 class="mb-3 text-xs font-medium">{$t('analytics.weekdayDetails', {
				day: fullDay.format(exampleDay(selected.day)),
				count: number.format(selected.count)
			})}</h4>
			<HorizontalBars items={(selected.hours ?? []).filter((item) => item.count > 0).map((item) => ({
				id: String(item.hour),
				label: hourLabel.format(new Date(Date.UTC(2026, 0, 4, item.hour))),
				count: item.count
			}))} />
		</div>
	{/if}
{/if}
