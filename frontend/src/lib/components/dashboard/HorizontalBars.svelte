<script lang="ts">
	import { locale, t } from '$lib/i18n';
	import * as Tooltip from '$lib/components/ui/tooltip';
	import ChartTooltip from './ChartTooltip.svelte';

	let { items }: { items: { id: string; label: string; count: number }[] } = $props();
	const max = $derived(Math.max(1, ...items.map((item) => item.count)));
	const number = $derived(new Intl.NumberFormat($locale));
</script>

{#if items.length === 0}
	<p class="text-sm text-muted-foreground">{$t('analytics.noData')}</p>
{:else}
	<ul class="space-y-3">
		{#each items as item (item.id)}
			{@const count = number.format(item.count)}
			<Tooltip.Root>
				<Tooltip.Trigger>
					{#snippet child({ props: { type: _type, disabled: _disabled, tabindex: _tabindex, ...props } })}
						<li {...props}>
							<div class="mb-1.5 flex items-start justify-between gap-3 text-sm">
								<span class="min-w-0 wrap-anywhere">{item.label}</span>
								<span class="shrink-0 font-medium tabular-nums">{count}</span>
							</div>
							<div class="h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true">
								<div class="h-full rounded-full bg-(--analytics-chart)" style:width={`${(item.count / max) * 100}%`}></div>
							</div>
						</li>
					{/snippet}
				</Tooltip.Trigger>
				<ChartTooltip label={item.label} value={count} />
			</Tooltip.Root>
		{/each}
	</ul>
{/if}
