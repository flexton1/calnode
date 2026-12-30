<script lang="ts">
	import * as Tooltip from '$lib/components/ui/tooltip';

	let { label, value, anchor }: {
		label: string;
		value: string;
		anchor?: string | HTMLElement | null;
	} = $props();
</script>

<Tooltip.Content
	customAnchor={anchor}
	collisionPadding={8}
	sideOffset={4}
	hideWhenDetached
	role="tooltip"
	class="max-w-64 items-start gap-3 print:hidden"
>
	<span class="min-w-0 wrap-anywhere">{label}</span>
	<span class="shrink-0 font-semibold tabular-nums">{value}</span>
</Tooltip.Content>
