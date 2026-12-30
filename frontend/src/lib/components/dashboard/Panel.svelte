<script lang="ts">
	import type { Snippet } from 'svelte';

	let { title, description, class: className = '', children }: {
		title: string;
		description: string;
		class?: string;
		children: Snippet;
	} = $props();
</script>

<section aria-label={title} class="rounded-xl border bg-card p-4 text-card-foreground sm:p-5 {className}">
	<h3 class="text-sm font-semibold">{title}</h3>
	<p class="mt-1 mb-5 text-xs text-muted-foreground">{description}</p>
	{@render children()}
</section>
