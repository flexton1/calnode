<script lang="ts">
	import { base } from '$app/paths';
	import { t } from '$lib/i18n';

	let { active }: { active: 'dashboard' | 'booking-links' } = $props();

	const tabs = $derived([
		{ id: 'dashboard', href: base + '/', label: $t('home.tabs.dashboard') },
		{ id: 'booking-links', href: base + '/booking-links', label: $t('home.tabs.bookingLinks') }
	]);
</script>

<header class="mb-6">
	<h1 class="text-2xl font-semibold tracking-tight">{$t('layout.nav.home')}</h1>
	<nav aria-label={$t('layout.nav.home')} class="mt-3 flex gap-5 border-b">
		{#each tabs as tab (tab.id)}
			<a
				href={tab.href}
				aria-current={tab.id === active ? 'page' : undefined}
				class="-mb-px border-b-2 px-1 py-2.5 text-sm font-medium transition-colors focus-visible:outline-2 focus-visible:outline-ring
					{tab.id === active
						? 'border-foreground font-semibold text-foreground'
						: 'border-transparent text-muted-foreground hover:border-border hover:text-foreground'}"
			>
				{tab.label}
			</a>
		{/each}
	</nav>
</header>
