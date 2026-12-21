<script lang="ts">
	import SunIcon from '@lucide/svelte/icons/sun';
	import MoonIcon from '@lucide/svelte/icons/moon';
	import { Switch } from '$lib/components/ui/switch';
	import { buttonVariants } from '$lib/components/ui/button';
	import * as Tooltip from '$lib/components/ui/tooltip';
	import { cn } from '$lib/utils';
	import { t } from '$lib/i18n';
	import { theme, setTheme, toggleTheme } from '$lib/theme.svelte';

	// `row`: a sidebar footer row (icon, label, Switch) — the whole row is the hit area.
	// `floating`: a round icon button pinned bottom-left, for the pages without a sidebar.
	let { variant = 'row' }: { variant?: 'row' | 'floating' } = $props();

	const isDark = $derived(theme.current === 'dark');
	let switchEl: HTMLElement | null = $state(null);

	// The reveal circle grows from the centre of the control that was used.
	function centreOf(el: Element | null) {
		if (!el) return undefined;
		const r = el.getBoundingClientRect();
		return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
	}
</script>

{#snippet icon()}
	<!-- Both glyphs share one box and swap with a turn + scale, so the change reads as
	     the sun setting into the moon rather than an icon blinking. -->
	<span class="relative inline-flex size-4 shrink-0" aria-hidden="true">
		<SunIcon
			class="absolute inset-0 size-4 transition-all duration-500 ease-out {isDark
				? '-rotate-90 scale-0 opacity-0'
				: 'rotate-0 scale-100 opacity-100'}"
		/>
		<MoonIcon
			class="absolute inset-0 size-4 transition-all duration-500 ease-out {isDark
				? 'rotate-0 scale-100 opacity-100'
				: 'rotate-90 scale-0 opacity-0'}"
		/>
	</span>
{/snippet}

{#if variant === 'row'}
	<label
		for="theme-toggle"
		class="flex w-full cursor-pointer select-none items-center gap-2.5 rounded-md px-2.5 py-2 text-sm font-medium text-sidebar-foreground/60 transition-colors hover:bg-sidebar-accent/60 hover:text-sidebar-accent-foreground"
	>
		<span class="opacity-80">{@render icon()}</span>
		<span class="flex-1 truncate">{$t('layout.theme.darkMode')}</span>
		<Switch
			id="theme-toggle"
			size="sm"
			bind:ref={switchEl}
			checked={isDark}
			onCheckedChange={(on) => setTheme(on ? 'dark' : 'light', centreOf(switchEl))}
		/>
	</label>
{:else}
	<div class="fixed bottom-4 left-4 z-40">
		<Tooltip.Provider>
			<Tooltip.Root>
				<Tooltip.Trigger
					class={cn(
						buttonVariants({ variant: 'outline', size: 'icon' }),
						'rounded-full bg-background/80 shadow-sm backdrop-blur supports-[backdrop-filter]:bg-background/60'
					)}
					aria-label={isDark ? $t('layout.theme.switchToLight') : $t('layout.theme.switchToDark')}
					onclick={(e: MouseEvent) => toggleTheme(centreOf(e.currentTarget as Element))}
				>
					{@render icon()}
				</Tooltip.Trigger>
				<Tooltip.Content side="right">
					{isDark ? $t('layout.theme.switchToLight') : $t('layout.theme.switchToDark')}
				</Tooltip.Content>
			</Tooltip.Root>
		</Tooltip.Provider>
	</div>
{/if}
