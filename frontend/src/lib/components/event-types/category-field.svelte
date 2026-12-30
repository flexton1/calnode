<script lang="ts">
	import type { EventTypeCategory } from '$lib/api';
	import { base } from '$app/paths';
	import { Label } from '$lib/components/ui/label';
	import { t } from '$lib/i18n';
	import { currentUser } from '$lib/stores';

	let {
		value = $bindable(),
		categories,
		failed,
		retry
	}: { value: string; categories: EventTypeCategory[] | null; failed: boolean; retry: () => void } = $props();
</script>

<div class="space-y-1.5">
	<Label for="et-category">{$t('eventCategories.field.label')}</Label>
	<select
		id="et-category"
		aria-describedby="et-category-hint"
		bind:value
		disabled={categories === null}
		class="h-9 w-full rounded-md border border-input bg-background px-3 text-base text-foreground shadow-xs focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50 disabled:opacity-50 md:text-sm"
	>
		<option value="">{categories === null && !failed ? $t('common.loading') : $t('eventCategories.field.none')}</option>
		{#if value && !categories?.some((category) => category.id === value)}
			<option value={value}>{$t('eventCategories.field.unavailable')}</option>
		{/if}
		{#each categories ?? [] as category (category.id)}
			<option value={category.id}>{category.name}</option>
		{/each}
	</select>
	<div id="et-category-hint" class="space-y-1 text-xs text-muted-foreground">
		{#if failed}
			<p role="status">{$t('eventCategories.loadError')}</p>
			<button type="button" class="font-medium text-foreground underline underline-offset-2" onclick={retry}>
				{$t('eventCategories.retry')}
			</button>
		{:else}
			<p>{$t('eventCategories.field.hint')}</p>
			{#if $currentUser?.is_admin}
				<a href={base + '/settings/event-categories'} class="inline-block font-medium text-foreground underline underline-offset-2">
					{$t('eventCategories.field.manage')}
				</a>
			{/if}
		{/if}
	</div>
</div>
