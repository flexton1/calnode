<script lang="ts">
	import HomeSetup from '$lib/components/home-setup.svelte';
	import HomeTabs from '$lib/components/home-tabs.svelte';
	import { t } from '$lib/i18n';
</script>

<svelte:head><title>{$t('home.tabs.bookingLinks')} — Calnode</title></svelte:head>

<HomeTabs active="booking-links" />

<div class="space-y-3">
	<HomeSetup />
</div>
