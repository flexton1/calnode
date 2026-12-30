<script lang="ts">
	import { ChevronDown } from '@lucide/svelte';
	import Dashboard from '$lib/components/dashboard/Dashboard.svelte';
	import HomeSetup from '$lib/components/home-setup.svelte';
	import HomeTabs from '$lib/components/home-tabs.svelte';
	import { t } from '$lib/i18n';

	let setupVisited = $state(false);
</script>

<svelte:head><title>{$t('dashboard.headTitle')}</title></svelte:head>

<HomeTabs active="dashboard" />
<Dashboard />

<details
	class="group mt-8 rounded-lg border bg-card"
	ontoggle={(event) => { if (event.currentTarget.open) setupVisited = true; }}
>
	<summary class="flex cursor-pointer list-none items-center justify-between gap-3 rounded-lg px-4 py-3 text-sm font-medium hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
		{$t('home.setup')}
		<ChevronDown class="size-4 text-muted-foreground group-open:rotate-180" aria-hidden="true" />
	</summary>
	{#if setupVisited}
		<div class="space-y-3 border-t px-4 py-4 sm:px-6">
			<HomeSetup />
		</div>
	{/if}
</details>
