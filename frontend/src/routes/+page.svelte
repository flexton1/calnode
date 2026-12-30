<script lang="ts">
	import Dashboard from '$lib/components/dashboard/Dashboard.svelte';
	import HomeTabs from '$lib/components/home-tabs.svelte';
	import { t } from '$lib/i18n';
</script>

<svelte:head><title>{$t('dashboard.headTitle')}</title></svelte:head>

<HomeTabs active="dashboard" />
<Dashboard />
