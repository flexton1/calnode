<script lang="ts">
	import { locale, t } from '$lib/i18n';
	import { chartScale, dateFromIso, type TrendPoint } from './report';

	let { points }: { points: TrendPoint[] } = $props();
	let canvas: HTMLCanvasElement | undefined = $state();
	let width = $state(0);
	let themeVersion = $state(0);
	let dataOpen = $state(false);
	const height = 164;
	const scale = $derived(chartScale(points.map((point) => point.count)));
	const number = $derived(new Intl.NumberFormat($locale));
	const dateLabel = $derived(new Intl.DateTimeFormat($locale, {
		month: 'short', day: 'numeric', timeZone: 'UTC'
	}));
	const tickSteps = $derived(width > 0 && width < 250 ? 2 : 4);
	const tickIndices = $derived([...new Set(Array.from({ length: tickSteps + 1 }, (_, index) =>
		Math.round(index * (points.length - 1) / tickSteps)))]);

	$effect(() => {
		void themeVersion;
		if (!canvas || width === 0 || points.length === 0) return;
		const pixelRatio = window.devicePixelRatio || 1;
		canvas.width = Math.round(width * pixelRatio);
		canvas.height = Math.round(height * pixelRatio);
		const context = canvas.getContext('2d');
		if (!context) return;
		context.scale(pixelRatio, pixelRatio);

		const color = getComputedStyle(canvas).getPropertyValue('--analytics-chart').trim();
		const border = getComputedStyle(canvas).getPropertyValue('--border').trim();
		context.strokeStyle = border;
		for (let level = 0; level <= 4; level++) {
			const y = 3 + level * (height - 6) / 4;
			context.beginPath();
			context.moveTo(0, y);
			context.lineTo(width, y);
			context.stroke();
		}
		const coords = points.map((point, index) => ({
			x: points.length === 1 ? width / 2 : 3 + index * (width - 6) / (points.length - 1),
			y: 3 + (1 - point.count / scale.ceiling) * (height - 6)
		}));
		const first = coords[0];
		const last = coords[coords.length - 1];
		const gradient = context.createLinearGradient(0, 0, 0, height);
		gradient.addColorStop(0, `color-mix(in oklab, ${color} 24%, transparent)`);
		gradient.addColorStop(1, `color-mix(in oklab, ${color} 3%, transparent)`);
		context.beginPath();
		context.moveTo(first.x, height - 3);
		for (const { x, y } of coords) context.lineTo(x, y);
		context.lineTo(last.x, height - 3);
		context.closePath();
		context.fillStyle = gradient;
		context.fill();

		context.beginPath();
		context.moveTo(first.x, first.y);
		for (const { x, y } of coords) context.lineTo(x, y);
		context.strokeStyle = color;
		context.lineJoin = 'round';
		context.lineWidth = 2;
		context.stroke();
		context.beginPath();
		context.arc(last.x, last.y, 3, 0, 2 * Math.PI);
		context.fillStyle = color;
		context.fill();
	});

	// The chart colors follow the shell theme, including changes while this report is open.
	$effect(() => {
		const observer = new MutationObserver(() => { themeVersion++; });
		observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
		return () => observer.disconnect();
	});
</script>

{#if points.length === 0}
	<p class="text-sm text-muted-foreground">{$t('analytics.noData')}</p>
{:else}
	<div class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2.5" aria-hidden="true">
		<div class="flex h-[164px] flex-col justify-between py-0.5 text-right text-[11px] leading-none text-muted-foreground tabular-nums">
			{#each scale.levels as level (level)}
				<span>{number.format(level)}</span>
			{/each}
		</div>
		<div bind:clientWidth={width} class="min-w-0">
			<canvas bind:this={canvas} class="block h-[164px] w-full"></canvas>
			<div class="mt-2 flex justify-between gap-1.5 text-[11px] whitespace-nowrap text-muted-foreground">
				{#each tickIndices as index (index)}
					<span class="truncate">{dateLabel.format(dateFromIso(points[index].date))}</span>
				{/each}
			</div>
		</div>
	</div>
	<details bind:open={dataOpen} class="mt-4 text-xs">
		<summary class="w-fit cursor-pointer rounded text-muted-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none">
			{$t('analytics.viewTrendData')}
		</summary>
		{#if dataOpen}
			<div class="mt-2 max-h-48 overflow-auto rounded-md border">
				<table class="w-full text-left">
					<thead class="sticky top-0 border-b bg-card">
						<tr>
							<th scope="col" class="px-2 py-1.5 font-medium">{$t('analytics.date')}</th>
							<th scope="col" class="px-2 py-1.5 text-right font-medium">{$t('analytics.count')}</th>
						</tr>
					</thead>
					<tbody class="divide-y">
						{#each points as point (point.date)}
							<tr>
								<td class="px-2 py-1.5"><time datetime={point.date}>{dateLabel.format(dateFromIso(point.date))}</time></td>
								<td class="px-2 py-1.5 text-right tabular-nums">{number.format(point.count)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</details>
{/if}
