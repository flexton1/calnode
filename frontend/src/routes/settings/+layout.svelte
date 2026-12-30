<script lang="ts">
	import { page } from '$app/stores';
	import { base } from '$app/paths';
	import { goto } from '$app/navigation';
	import { currentUser } from '$lib/stores';
	import { t } from '$lib/i18n';
	import type { Snippet } from 'svelte';

	let { children }: { children: Snippet } = $props();

	const navItems = $derived([
		{ section: $t('settings.nav.section.account'), href: `${base}/settings/profile`, label: $t('settings.nav.profile') },
		{ section: $t('settings.nav.section.account'), href: `${base}/settings/notifications`, label: $t('settings.nav.notifications') },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/branding`, label: $t('settings.nav.branding'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/event-categories`, label: $t('eventCategories.title'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/email`, label: $t('settings.nav.email'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/google`, label: $t('settings.nav.google'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/zoom`, label: $t('settings.nav.zoom'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/video`, label: $t('settings.nav.video'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/storage`, label: $t('settings.nav.storage'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/payments`, label: $t('settings.nav.payments'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/ai`, label: $t('settings.nav.ai'), adminOnly: true },
		{ section: $t('settings.nav.section.workspace'), href: `${base}/settings/tracking`, label: $t('settings.nav.tracking'), adminOnly: true },
	]);

	const visibleNavItems = $derived(navItems.filter((item) => !item.adminOnly || $currentUser?.is_admin));
	const sections = $derived([...new Set(visibleNavItems.map(({ section }) => section))]);
	const activeItem = $derived(visibleNavItems.find((item) => $page.url.pathname.startsWith(item.href)));
</script>

<svelte:head><title>{$t('settings.headTitle')}</title></svelte:head>

<div class="mb-4 sm:mb-8">
	<h1 class="text-2xl font-semibold tracking-tight">{$t('settings.title')}</h1>
	<p class="mt-1 text-sm text-muted-foreground">{$t('settings.subtitle')}</p>
</div>

<div class="flex flex-col gap-4 sm:flex-row sm:gap-8">
	<nav class="shrink-0 sm:w-44" aria-label={$t('settings.title')}>
		<select
			aria-label={$t('settings.title')}
			class="h-10 w-full rounded-md border border-input bg-background px-3 text-base text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 sm:hidden"
			value={activeItem?.href ?? ''}
			onchange={(event) => { void goto(event.currentTarget.value); }}
		>
			<option value="" disabled>{$t('common.select')}</option>
			{#each sections as section (section)}
				<optgroup label={section}>
					{#each visibleNavItems.filter((item) => item.section === section) as item (item.href)}
						<option value={item.href}>{item.label}</option>
					{/each}
				</optgroup>
			{/each}
		</select>
		<ul class="hidden space-y-0.5 sm:block">
			{#each visibleNavItems as item, i}
				{#if item.section !== visibleNavItems[i - 1]?.section}
					<li class="col-span-full mb-1 px-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground/60 first:mt-0 mt-4">
						{item.section}
					</li>
				{/if}
				{@const active = item === activeItem}
				<li>
					<a
						href={item.href}
						aria-current={active ? 'page' : undefined}
						class="block rounded-md px-3 py-2 text-sm font-medium transition-colors
							{active
								? 'bg-accent text-accent-foreground'
								: 'text-muted-foreground hover:bg-accent/50 hover:text-accent-foreground'}"
					>
						{item.label}
					</a>
				</li>
			{/each}
		</ul>
	</nav>

	<div class="min-w-0 flex-1">
		{@render children()}
	</div>
</div>
