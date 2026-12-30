<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { api, type EventTypeCategory } from '$lib/api';
	import { eventTypeCategoriesPath as path } from '$lib/event-type-categories.svelte';
	import { Button } from '$lib/components/ui/button';
	import { ConfirmDialog } from '$lib/components/ui/confirm-dialog';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { t, tr } from '$lib/i18n';
	import { currentUser } from '$lib/stores';
	import { toast } from 'svelte-sonner';

	let categories = $state<EventTypeCategory[]>([]);
	let loading = $state(true);
	let loadFailed = $state(false);
	let saving = $state(false);
	let newName = $state('');
	let editingId = $state<string | null>(null);
	let editedName = $state('');
	let editInput = $state<HTMLInputElement | null>(null);
	let deleting = $state<EventTypeCategory | null>(null);
	let deleteOpen = $state(false);

	const ordered = $derived([...categories].sort((a, b) => a.name.localeCompare(b.name)));

	onMount(() => {
		if ($currentUser?.is_admin) void load();
	});

	async function load() {
		loading = true;
		loadFailed = false;
		try {
			const { items } = await api.get<{ items: EventTypeCategory[] }>(path);
			categories = items;
		} catch {
			loadFailed = true;
		} finally {
			loading = false;
		}
	}

	async function change(action: () => Promise<void>, errorMessage: string) {
		if (saving) return false;
		saving = true;
		try {
			await action();
			return true;
		} catch (error) {
			toast.error(error instanceof Error ? error.message : errorMessage);
			return false;
		} finally {
			saving = false;
		}
	}

	function create(event: SubmitEvent) {
		event.preventDefault();
		const name = newName.trim();
		if (!name) return;
		void change(async () => {
			const category = await api.post<EventTypeCategory>(path, { name });
			categories = [...categories, category];
			newName = '';
		}, tr('eventCategories.createError'));
	}

	async function startEdit(category: EventTypeCategory) {
		editingId = category.id;
		editedName = category.name;
		await tick();
		editInput?.focus();
		editInput?.select();
	}

	async function finishEdit(id: string) {
		editingId = null;
		await tick();
		document.getElementById('category-rename-' + id)?.focus();
	}

	async function rename(event: SubmitEvent, id: string) {
		event.preventDefault();
		const name = editedName.trim();
		if (!name) return;
		const renamed = await change(async () => {
			const category = await api.patch<EventTypeCategory>(path + '/' + id, { name });
			categories = categories.map((item) => (item.id === id ? category : item));
		}, tr('eventCategories.renameError'));
		if (renamed) await finishEdit(id);
	}

	function confirmDelete(category: EventTypeCategory) {
		deleting = category;
		deleteOpen = true;
	}

	function remove() {
		const id = deleting?.id;
		if (!id) return;
		void change(async () => {
			await api.del(path + '/' + id);
			categories = categories.filter((item) => item.id !== id);
			if (editingId === id) editingId = null;
			deleting = null;
		}, tr('eventCategories.deleteError'));
	}
</script>

{#if !$currentUser?.is_admin}
	<p class="text-sm text-muted-foreground">{$t('common.adminRequired')}</p>
{:else}
	<section class="max-w-xl rounded-lg border bg-card p-4 sm:p-6" aria-labelledby="event-categories-title">
		<h2 id="event-categories-title" class="text-base font-semibold">{$t('eventCategories.title')}</h2>
		<p class="mt-1 text-sm text-muted-foreground">{$t('eventCategories.description')}</p>

		{#if loading}
			<p class="mt-4 text-sm text-muted-foreground" role="status">{$t('common.loading')}</p>
		{:else if loadFailed}
			<p class="mt-4 text-sm" role="alert">{$t('eventCategories.loadError')}</p>
			<Button class="mt-3" variant="outline" onclick={load}>{$t('eventCategories.retry')}</Button>
		{:else}
			<form class="mt-5 flex flex-wrap items-end gap-2" onsubmit={create}>
				<div class="min-w-36 flex-1 space-y-1.5">
					<Label for="new-category-name">{$t('eventCategories.newName')}</Label>
					<Input id="new-category-name" bind:value={newName} maxlength={80} required disabled={saving} />
				</div>
				<Button type="submit" disabled={saving || !newName.trim()}>{$t('eventCategories.create')}</Button>
			</form>

			{#if ordered.length}
				<ul class="mt-5 divide-y border-y">
					{#each ordered as category (category.id)}
						<li class="py-2.5">
							{#if editingId === category.id}
								<form class="flex flex-wrap items-center gap-2" onsubmit={(event) => rename(event, category.id)}>
									<Input
										class="min-w-36 flex-1"
										aria-label={$t('eventCategories.newName')}
										bind:ref={editInput}
										bind:value={editedName}
										maxlength={80}
										required
										disabled={saving}
									/>
									<Button type="submit" size="sm" disabled={saving || !editedName.trim()}>{$t('common.save')}</Button>
									<Button size="sm" variant="ghost" disabled={saving} onclick={() => finishEdit(category.id)}>{$t('common.cancel')}</Button>
								</form>
							{:else}
								<div class="flex flex-wrap items-center justify-between gap-2">
									<span class="min-w-0 break-words text-sm font-medium">{category.name}</span>
									<div class="flex flex-wrap items-center gap-1">
										<Button id={'category-rename-' + category.id} size="sm" variant="ghost" disabled={saving} aria-label={$t('eventCategories.renameNamed', { name: category.name })} onclick={() => startEdit(category)}>
											{$t('eventCategories.rename')}
										</Button>
										<Button size="sm" variant="ghost" disabled={saving} aria-label={$t('eventCategories.deleteNamed', { name: category.name })} onclick={() => confirmDelete(category)}>
											{$t('common.delete')}
										</Button>
									</div>
								</div>
							{/if}
						</li>
					{/each}
				</ul>
			{:else}
				<p class="mt-5 border-t pt-4 text-sm text-muted-foreground">{$t('eventCategories.empty')}</p>
			{/if}
		{/if}
	</section>

	<ConfirmDialog
		bind:open={deleteOpen}
		title={$t('eventCategories.deleteTitle')}
		description={$t('eventCategories.deleteDescription', { name: deleting?.name ?? '' })}
		confirmText={$t('common.delete')}
		destructive
		onConfirm={remove}
	/>
{/if}
