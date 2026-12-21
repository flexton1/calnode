<script lang="ts">
	import { Toaster as Sonner, type ToasterProps } from "svelte-sonner";
	import { theme } from "$lib/theme.svelte";

	let { ...restProps }: ToasterProps = $props();
</script>

<Sonner theme={theme.current} class="toaster group" richColors {...restProps} />
