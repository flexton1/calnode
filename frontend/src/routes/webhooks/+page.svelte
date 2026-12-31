<script lang="ts">
	import { onMount, tick } from 'svelte';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import { toast } from 'svelte-sonner';
	import { api, type EventType, type Webhook, type WebhookDelivery, type WebhookFormat } from '$lib/api';
	import { Button, buttonVariants } from '$lib/components/ui/button';
	import { ConfirmDialog } from '$lib/components/ui/confirm-dialog';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Checkbox } from '$lib/components/ui/checkbox';
	import { Badge } from '$lib/components/ui/badge';
	import * as Tooltip from '$lib/components/ui/tooltip';
	import { t, tr, localeTag } from '$lib/i18n';

	let items: Webhook[] = $state([]);
	let loading = $state(true);
	let error = $state('');
	let showForm = $state(false);
	let editing = $state<Webhook | null>(null);
	let urlInput = $state<HTMLInputElement | null>(null);
	let eventTypes = $state<EventType[]>([]);
	let eventTypesLoading = $state(true);
	let eventTypesError = $state(false);
	const selectClass = 'h-8 w-full rounded-lg border border-input bg-background px-2.5 text-sm focus-visible:border-ring focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-ring/50 disabled:opacity-60';

	const allEvents = [
		'booking.created',
		'booking.cancelled',
		'booking.rescheduled',
		'booking.rsvp',
		'booking.reminder',
		'booking.acceptance_nudge',
		'booking.answered',
		'recording.completed',
		'transcript.ready',
		'notes.ready'
	];

	// Payload field catalog (keys must match the backend's webhook field keys).
	// `pii` flags personal data so the operator chooses consciously what leaves the system.
	type FieldDef = { key: string; label: string; pii?: boolean };
	const fieldGroups = $derived<{ group: string; pii?: boolean; fields: FieldDef[] }[]>([
		{ group: $t('webhooks.fieldGroup.booking'), fields: [
			{ key: 'id', label: $t('webhooks.fields.booking.id') },
			{ key: 'status', label: $t('webhooks.fields.booking.status') },
			{ key: 'start_at', label: $t('webhooks.fields.booking.start_at') },
			{ key: 'end_at', label: $t('webhooks.fields.booking.end_at') },
			{ key: 'created_at', label: $t('webhooks.fields.booking.created_at') },
			{ key: 'location_value', label: $t('webhooks.fields.booking.location_value') },
			{ key: 'cancellation_reason', label: $t('webhooks.fields.booking.cancellation_reason') },
			{ key: 'previous_start_at', label: $t('webhooks.fields.booking.previous_start_at') },
			{ key: 'previous_end_at', label: $t('webhooks.fields.booking.previous_end_at') },
			{ key: 'rsvp_status', label: $t('webhooks.fields.booking.rsvp_status') },
			{ key: 'invite_delivery', label: $t('webhooks.fields.booking.invite_delivery') },
		] },
		{ group: $t('webhooks.fieldGroup.payment'), fields: [
			{ key: 'payment_status', label: $t('webhooks.fields.payment.payment_status') },
			{ key: 'amount_paid_cents', label: $t('webhooks.fields.payment.amount_paid_cents') },
			{ key: 'amount_paid_currency', label: $t('webhooks.fields.payment.amount_paid_currency') },
		] },
		{ group: $t('webhooks.fieldGroup.eventType'), fields: [
			{ key: 'event_type_slug', label: $t('webhooks.fields.eventType.event_type_slug') },
			{ key: 'event_type_name', label: $t('webhooks.fields.eventType.event_type_name') },
		] },
		{ group: $t('webhooks.fieldGroup.host'), fields: [
			{ key: 'host_id', label: $t('webhooks.fields.host.host_id') },
			{ key: 'host_name', label: $t('webhooks.fields.host.host_name') },
			{ key: 'host_email', label: $t('webhooks.fields.host.host_email'), pii: true },
		] },
		{ group: $t('webhooks.fieldGroup.attendee'), pii: true, fields: [
			{ key: 'attendee_name', label: $t('webhooks.fields.attendee.attendee_name'), pii: true },
			{ key: 'attendee_email', label: $t('webhooks.fields.attendee.attendee_email'), pii: true },
			{ key: 'attendee_timezone', label: $t('webhooks.fields.attendee.attendee_timezone'), pii: true },
		] },
		{ group: $t('webhooks.fieldGroup.intake'), pii: true, fields: [
			{ key: 'answers', label: $t('webhooks.fields.intake.answers'), pii: true },
		] },
	]);
	// Keys are stable identifiers; only the labels above follow the locale.
	const allFieldKeys = [
		'id', 'status', 'start_at', 'end_at', 'created_at', 'location_value',
		'cancellation_reason', 'previous_start_at', 'previous_end_at', 'rsvp_status', 'invite_delivery',
		'payment_status', 'amount_paid_cents', 'amount_paid_currency',
		'event_type_slug', 'event_type_name',
		'host_id', 'host_name', 'host_email',
		'attendee_name', 'attendee_email', 'attendee_timezone',
		'answers'
	];

	type WebhookForm = {
		url: string;
		format: WebhookFormat;
		events: string[];
		fields: string[];
		scope: 'all' | 'selected';
		eventTypeIds: string[];
	};

	function webhookForm(webhook?: Webhook): WebhookForm {
		const eventTypeIds = webhook?.event_type_ids ?? [];
		return {
			url: webhook?.url ?? '',
			format: webhook?.format ?? 'calnode',
			events: [...(webhook?.events ?? ['booking.created', 'booking.cancelled'])],
			fields: [...(webhook?.fields ?? allFieldKeys)],
			scope: eventTypeIds.length > 0 ? 'selected' : 'all',
			eventTypeIds: [...eventTypeIds]
		};
	}

	let form = $state(webhookForm());
	const selectedEvents = $derived(form.format === 'calendly' ? ['booking.created'] : form.events);
	const eventTypeById = $derived(new Map(eventTypes.map((eventType) => [eventType.id, eventType])));
	const selectableEventTypes = $derived(eventTypes.filter((eventType) => !eventType.archived || form.eventTypeIds.includes(eventType.id)));
	const unavailableEventTypeIds = $derived(form.eventTypeIds.filter((id) => !eventTypeById.has(id)));

	let previewEvent = $state('');
	const activePreviewEvent = $derived(selectedEvents.includes(previewEvent) ? previewEvent : selectedEvents[0]);
	let preview = $state('');
	let previewError = $state(false);
	let previewRevision = $state(0);

	// Delivery log (lazy-loaded per webhook).
	let deliveryPanel = $state<{
		id: string;
		items: WebhookDelivery[];
		loading: boolean;
		error: boolean;
	} | null>(null);
	let saving = $state(false);
	let formError = $state('');
	let deleteOpen = $state(false);
	let deleteId = $state('');

	async function load() {
		error = '';
		try {
			const res = await api.get<{ items: Webhook[] }>('/v1/webhooks');
			items = res.items.map((webhook) => ({
				...webhook,
				events: [...new Set(webhook.events)],
				event_type_ids: [...new Set(webhook.event_type_ids)]
			}));
		} catch (e: any) {
			error = e.message;
		} finally {
			loading = false;
		}
	}

	async function loadEventTypes() {
		eventTypesLoading = true;
		eventTypesError = false;
		try {
			const res = await api.get<{ items: EventType[] }>('/v1/event-types');
			eventTypes = res.items;
		} catch {
			eventTypesError = true;
		} finally {
			eventTypesLoading = false;
		}
	}

	onMount(() => {
		void load();
		void loadEventTypes();
	});

	$effect(() => {
		const request = {
			format: form.format,
			event: activePreviewEvent,
			fields: form.format === 'calnode' ? [...form.fields] : undefined
		};
		const revision = previewRevision;
		if (!showForm || !request.event) return;
		preview = '';
		previewError = false;
		let current = true;
		const pending = setTimeout(async () => {
			try {
				const body = await api.post<unknown>('/v1/webhooks/preview', request);
				if (current && revision === previewRevision) preview = JSON.stringify(body, null, 2);
			} catch {
				if (current && revision === previewRevision) previewError = true;
			}
		}, 150);
		return () => {
			current = false;
			clearTimeout(pending);
		};
	});

	async function openForm(webhook?: Webhook) {
		editing = webhook ?? null;
		form = webhookForm(webhook);
		formError = '';
		previewEvent = '';
		showForm = true;
		await tick();
		urlInput?.focus();
	}

	async function save() {
		if (saving) return;
		formError = '';
		const url = form.url.trim();
		if (!editing) {
			if (!url) { formError = tr('webhooks.validation.url'); return; }
			if (!/^https:\/\//i.test(url)) { formError = tr('webhooks.validation.https'); return; }
		}
		if (selectedEvents.length === 0) { formError = tr('webhooks.validation.events'); return; }
		if (form.scope === 'selected' && form.eventTypeIds.length === 0) {
			formError = tr('webhooks.validation.eventTypes');
			return;
		}
		const settings = {
			events: selectedEvents,
			fields: form.format === 'calnode' ? form.fields : undefined,
			event_type_ids: form.scope === 'all' ? [] : form.eventTypeIds
		};
		saving = true;
		try {
			if (editing) {
				await api.patch(`/v1/webhooks/${editing.id}`, settings);
			} else {
				await api.post('/v1/webhooks', { ...settings, url, format: form.format });
			}
			showForm = false;
			await load();
		} catch (e) {
			formError = e instanceof Error ? e.message : tr('common.failed');
		} finally {
			saving = false;
		}
	}

	async function copyPreview() {
		try {
			await navigator.clipboard.writeText(preview);
			toast.success(tr('common.copiedShort'));
		} catch {
			toast.error(tr('common.copyClipboardError'));
		}
	}

	function del(id: string) {
		deleteId = id;
		deleteOpen = true;
	}

	async function doDelete() {
		const id = deleteId;
		try {
			await api.del(`/v1/webhooks/${id}`);
			if (deliveryPanel?.id === id) deliveryPanel = null;
			await load();
		} catch (e: any) {
			error = e.message;
		}
	}

	function fmtDate(iso: string) {
		return new Date(iso).toLocaleDateString(localeTag(), { dateStyle: 'medium' });
	}

	function toggleEvent(ev: string) {
		if (form.events.includes(ev)) {
			form.events = form.events.filter((e) => e !== ev);
		} else {
			form.events = [...form.events, ev];
		}
	}

	function toggleField(key: string) {
		form.fields = form.fields.includes(key)
			? form.fields.filter((f) => f !== key)
			: [...form.fields, key];
	}

	function toggleEventType(id: string) {
		form.eventTypeIds = form.eventTypeIds.includes(id)
			? form.eventTypeIds.filter((value) => value !== id)
			: [...form.eventTypeIds, id];
	}

	async function toggleDeliveries(id: string) {
		if (deliveryPanel?.id === id) { deliveryPanel = null; return; }
		deliveryPanel = { id, items: [], loading: true, error: false };
		const panel = deliveryPanel;
		try {
			const res = await api.get<{ items: WebhookDelivery[] }>(`/v1/webhooks/${id}/deliveries`);
			panel.items = res.items ?? [];
		} catch {
			panel.error = true;
		} finally {
			panel.loading = false;
		}
	}
</script>

<ConfirmDialog
	bind:open={deleteOpen}
	title={$t('webhooks.confirm.delete.title')}
	description={$t('webhooks.confirm.delete.description')}
	confirmText={$t('common.delete')}
	destructive
	onConfirm={doDelete}
/>

<svelte:head><title>{$t('webhooks.headTitle')}</title></svelte:head>

<div class="mb-8 flex flex-wrap items-center justify-between gap-4">
	<div>
		<h1 class="text-2xl font-semibold tracking-tight">{$t('webhooks.title')}</h1>
		<p class="mt-1 text-sm text-muted-foreground">{$t('webhooks.subtitle')}</p>
	</div>
	<Button disabled={saving} onclick={() => { if (showForm) showForm = false; else void openForm(); }}>
		{showForm ? $t('webhooks.new.toggleCancel') : $t('webhooks.new.toggleOpen')}
	</Button>
</div>

{#if showForm}
	<form class="mb-6 rounded-lg border bg-card p-4 sm:p-6" novalidate onsubmit={(e) => { e.preventDefault(); void save(); }}>
		<h2 class="mb-4 text-sm font-semibold">{editing ? $t('webhooks.editTitle') : $t('webhooks.new.title')}</h2>
		{#if formError}<p role="alert" class="mb-3 rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive">{formError}</p>{/if}

		<div class="grid gap-6 lg:grid-cols-2">
			<fieldset disabled={saving} class="min-w-0 space-y-4">
				<div class="space-y-1.5">
					<Label for="wh-url">{$t('webhooks.new.urlLabel')}</Label>
					<Input id="wh-url" type="url" bind:ref={urlInput} bind:value={form.url} readonly={!!editing} required placeholder={$t('webhooks.new.urlPlaceholder')} />
				</div>

				<div class="space-y-1.5">
					<Label for="wh-format">{$t('webhooks.format.label')}</Label>
					<select id="wh-format" class={selectClass} bind:value={form.format} disabled={!!editing}>
						<option value="calnode">{$t('webhooks.format.calnode')}</option>
						<option value="calendly">{$t('webhooks.format.calendly')}</option>
					</select>
					{#if form.format === 'calendly'}
						<p class="text-xs text-muted-foreground">{$t('webhooks.format.calendlyHelp')}</p>
					{/if}
				</div>

				<div class="space-y-1.5">
					<Label for="wh-event-types">{$t('webhooks.eventTypes.label')}</Label>
					<select id="wh-event-types" class={selectClass} bind:value={form.scope} aria-describedby={form.format === 'calendly' ? 'wh-calendly-scope' : undefined}>
						<option value="all">{$t('webhooks.eventTypes.all')}</option>
						<option value="selected">{$t('webhooks.eventTypes.selected')}</option>
					</select>
					{#if form.format === 'calendly'}
						<p id="wh-calendly-scope" class="text-xs text-muted-foreground">{$t('webhooks.format.calendlyScope')}</p>
					{/if}
					{#if form.scope === 'selected'}
						{#if eventTypesLoading}
							<p class="text-sm text-muted-foreground">{$t('common.loading')}</p>
						{:else if eventTypesError}
							<div class="flex flex-wrap items-center gap-2">
								<p class="text-sm text-destructive">{$t('webhooks.eventTypes.loadError')}</p>
								<Button variant="outline" size="xs" onclick={loadEventTypes}>{$t('common.refresh')}</Button>
							</div>
						{:else if selectableEventTypes.length === 0 && unavailableEventTypeIds.length === 0}
							<p class="text-sm text-muted-foreground">{$t('webhooks.eventTypes.empty')}</p>
						{:else}
							<fieldset class="max-h-52 space-y-2 overflow-auto rounded-lg border p-3" aria-label={$t('webhooks.eventTypes.selected')}>
								{#each selectableEventTypes as eventType (eventType.id)}
									<div class="flex items-center gap-2 text-sm">
										<Checkbox id={`wh-type-${eventType.id}`} checked={form.eventTypeIds.includes(eventType.id)} onCheckedChange={() => toggleEventType(eventType.id)} />
										<Label for={`wh-type-${eventType.id}`} class="min-w-0 cursor-pointer flex-wrap gap-x-2 gap-y-0 font-normal">
											{eventType.name} <span class="break-all text-xs text-muted-foreground">{eventType.slug}</span>
										</Label>
									</div>
								{/each}
								{#each unavailableEventTypeIds as id (id)}
									<div class="flex items-center gap-2 text-sm">
										<Checkbox id={`wh-type-${id}`} checked={true} onCheckedChange={() => toggleEventType(id)} />
										<Label for={`wh-type-${id}`} class="min-w-0 cursor-pointer flex-wrap gap-x-2 gap-y-0 font-normal">
											{$t('webhooks.eventTypes.unavailable')} <span class="break-all text-xs text-muted-foreground">{id}</span>
										</Label>
									</div>
								{/each}
							</fieldset>
						{/if}
					{/if}
				</div>

				{#if form.format === 'calnode'}
					<fieldset class="space-y-2">
						<legend class="mb-2 text-sm font-medium">{$t('webhooks.new.eventsTitle')}</legend>
						<div class="grid gap-2 sm:grid-cols-2 lg:grid-cols-1 xl:grid-cols-2">
							{#each allEvents as ev (ev)}
								<div class="flex items-center gap-2 font-mono text-sm">
									<Checkbox id={`wh-event-${ev}`} checked={form.events.includes(ev)} onCheckedChange={() => toggleEvent(ev)} />
									<Label for={`wh-event-${ev}`} class="cursor-pointer font-normal">{ev}</Label>
								</div>
							{/each}
						</div>
					</fieldset>

					<details open class="rounded-lg border p-3">
						<summary class="cursor-pointer text-sm font-medium">{$t('webhooks.new.fieldsTitle')}</summary>
						<div class="mt-3 space-y-3">
							{#each fieldGroups as grp (grp.group)}
								<fieldset class="space-y-1.5">
									<legend class="mb-1.5 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
										{grp.group}{#if grp.pii}<span class="ml-1.5 font-normal normal-case text-amber-600">{$t('webhooks.new.fieldsPii')}</span>{/if}
									</legend>
									<div class="grid gap-x-4 gap-y-2 sm:grid-cols-2 lg:grid-cols-1 xl:grid-cols-2">
										{#each grp.fields as f (f.key)}
											<div class="flex items-center gap-2 font-mono text-sm">
												<Checkbox id={`wh-field-${f.key}`} checked={form.fields.includes(f.key)} onCheckedChange={() => toggleField(f.key)} />
												<Label for={`wh-field-${f.key}`} class="cursor-pointer flex-wrap gap-x-1 gap-y-0 font-normal">
													{f.label}{#if f.pii}<span class="text-[10px] font-medium uppercase text-amber-600">{$t('webhooks.new.piiBadge')}</span>{/if}
												</Label>
											</div>
										{/each}
									</div>
								</fieldset>
							{/each}
						</div>
					</details>
				{/if}
			</fieldset>

			<section class="min-w-0 self-start overflow-hidden rounded-lg border bg-muted/30" aria-labelledby="wh-preview-title">
				<div class="space-y-2 border-b px-4 py-3">
					<div class="flex flex-wrap items-center justify-between gap-2">
						<h3 id="wh-preview-title" class="text-sm font-medium">{$t('webhooks.preview.title')}</h3>
						<Button variant="outline" size="xs" disabled={!activePreviewEvent || !preview || previewError} onclick={copyPreview}>{$t('webhooks.preview.copy')}</Button>
					</div>
					<p class="text-xs text-muted-foreground">{$t('webhooks.preview.description')}</p>
					{#if form.format === 'calnode' && form.fields.length === 0}
						<p class="text-xs text-muted-foreground">{$t('webhooks.preview.defaultFields')}</p>
					{/if}
					{#if selectedEvents.length > 1}
						<div class="flex flex-wrap items-center gap-2">
							<Label for="wh-preview-event">{$t('webhooks.preview.event')}</Label>
							<select id="wh-preview-event" class={`${selectClass} w-auto font-mono`} value={activePreviewEvent} onchange={(e) => { previewEvent = e.currentTarget.value; }}>
								{#each selectedEvents as event (event)}
									<option value={event}>{event}</option>
								{/each}
							</select>
						</div>
					{/if}
				</div>
				{#if !activePreviewEvent}
					<p class="p-4 text-sm text-muted-foreground">{$t('webhooks.validation.events')}</p>
				{:else if previewError}
					<div class="flex flex-wrap items-center gap-2 p-4">
						<p role="status" class="text-sm text-destructive">{$t('webhooks.preview.loadError')}</p>
						<Button variant="outline" size="xs" onclick={() => { previewRevision++; }}>{$t('common.refresh')}</Button>
					</div>
				{:else if preview}
					<!-- svelte-ignore a11y_no_noninteractive_tabindex (Keep the JSON scroll area keyboard accessible.) -->
					<pre tabindex="0" aria-label={$t('webhooks.preview.title')} class="max-h-[30rem] overflow-auto p-4 text-xs leading-relaxed focus-visible:outline-ring"><code>{preview}</code></pre>
				{:else}
					<p role="status" class="p-4 text-sm text-muted-foreground">{$t('common.loading')}</p>
				{/if}
			</section>
		</div>

		<div class="mt-5 flex gap-2">
			<Button type="submit" disabled={saving}>
				{#if editing}{saving ? $t('common.saving') : $t('common.save')}
				{:else}{saving ? $t('webhooks.new.creating') : $t('webhooks.new.create')}{/if}
			</Button>
			<Button variant="outline" disabled={saving} onclick={() => { showForm = false; }}>{$t('common.cancel')}</Button>
		</div>
	</form>
{/if}

{#if error}<p class="mb-4 rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive">{error}</p>{/if}

{#if loading}
	<p class="py-8 text-sm text-muted-foreground">{$t('common.loading')}</p>
{:else if items.length === 0}
	<div class="rounded-lg border border-dashed bg-card p-12 text-center">
		<p class="text-sm font-medium">{$t('webhooks.empty.title')}</p>
		<p class="mt-1 text-sm text-muted-foreground">{$t('webhooks.empty.description')}</p>
	</div>
{:else}
	<div class="overflow-x-auto rounded-lg border bg-card">
		<table class="w-full text-sm">
			<thead>
				<tr class="border-b">
					<th class="px-4 pb-3 pt-3 text-left text-xs font-medium text-muted-foreground">{$t('webhooks.table.url')}</th>
					<th class="px-4 pb-3 pt-3 text-left text-xs font-medium text-muted-foreground">{$t('webhooks.table.events')}</th>
					<th class="px-4 pb-3 pt-3 text-left text-xs font-medium text-muted-foreground">{$t('webhooks.eventTypes.label')}</th>
					<th class="px-4 pb-3 pt-3 text-left text-xs font-medium text-muted-foreground">{$t('webhooks.table.status')}</th>
					<th class="px-4 pb-3 pt-3 text-left text-xs font-medium text-muted-foreground">{$t('webhooks.table.created')}</th>
					<th class="px-4 pb-3 pt-3"></th>
				</tr>
			</thead>
			<tbody class="divide-y">
				<Tooltip.Provider>
					{#each items as wh (wh.id)}
						<tr class="transition-colors hover:bg-muted/30">
							<td class="max-w-xs px-4 py-3 text-xs">
								<div class="truncate font-mono" title={wh.url}>{wh.url}</div>
								<div class="mt-1 text-muted-foreground">{wh.format === 'calendly' ? $t('webhooks.format.calendly') : $t('webhooks.format.calnode')}</div>
							</td>
							<td class="px-4 py-3 text-xs text-muted-foreground">
								<div class="font-mono">{wh.format === 'calendly' ? 'invitee.created' : (wh.events ?? []).join(', ')}</div>
								{#if wh.format !== 'calendly'}
									<div class="mt-1">{$t('webhooks.fieldsCount', { count: (wh.fields ?? allFieldKeys).length })}</div>
								{/if}
							</td>
							<td class="px-4 py-3 text-xs text-muted-foreground">
								{#if wh.event_type_ids?.length}
									{wh.event_type_ids.map((id) => eventTypeById.get(id)?.name ?? $t('webhooks.eventTypes.unavailable')).join(', ')}
								{:else}
									{$t('webhooks.eventTypes.all')}
								{/if}
							</td>
							<td class="px-4 py-3">
								{#if wh.is_active}
									<Badge class="bg-green-50 text-green-700 border-green-200">{$t('common.active')}</Badge>
								{:else}
									<Badge variant="secondary">{$t('common.inactive')}</Badge>
								{/if}
							</td>
							<td class="px-4 py-3 text-muted-foreground">{fmtDate(wh.created_at)}</td>
							<td class="px-4 py-3 text-right whitespace-nowrap">
								<Tooltip.Root>
									<Tooltip.Trigger class={buttonVariants({ variant: 'ghost', size: 'icon' })} aria-label={$t('webhooks.editTitle')} disabled={saving} onclick={() => openForm(wh)}>
										<PencilIcon />
									</Tooltip.Trigger>
									<Tooltip.Content>{$t('webhooks.editTitle')}</Tooltip.Content>
								</Tooltip.Root>
								<Tooltip.Root>
									<Tooltip.Trigger class={buttonVariants({ variant: 'ghost', size: 'icon' })} aria-label={deliveryPanel?.id === wh.id ? $t('webhooks.tooltip.hideDeliveries') : $t('webhooks.tooltip.deliveries')} aria-expanded={deliveryPanel?.id === wh.id} onclick={() => toggleDeliveries(wh.id)}>
										<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="8" y1="6" x2="21" y2="6"/><line x1="8" y1="12" x2="21" y2="12"/><line x1="8" y1="18" x2="21" y2="18"/><line x1="3" y1="6" x2="3.01" y2="6"/><line x1="3" y1="12" x2="3.01" y2="12"/><line x1="3" y1="18" x2="3.01" y2="18"/></svg>
									</Tooltip.Trigger>
									<Tooltip.Content>{deliveryPanel?.id === wh.id ? $t('webhooks.tooltip.hideDeliveries') : $t('webhooks.tooltip.deliveries')}</Tooltip.Content>
								</Tooltip.Root>
								<Tooltip.Root>
									<Tooltip.Trigger class={buttonVariants({ variant: 'ghost', size: 'icon' })} aria-label={$t('webhooks.tooltip.delete')} disabled={saving} onclick={() => del(wh.id)}>
										<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4h6v2"/></svg>
									</Tooltip.Trigger>
									<Tooltip.Content>{$t('webhooks.tooltip.delete')}</Tooltip.Content>
								</Tooltip.Root>
							</td>
						</tr>
						{#if deliveryPanel?.id === wh.id}
							<tr class="bg-muted/20">
								<td colspan="6" class="px-4 py-3">
									{#if deliveryPanel.loading}
										<p role="status" class="text-xs text-muted-foreground">{$t('webhooks.deliveries.loading')}</p>
									{:else if deliveryPanel.error}
										<p role="status" class="text-xs text-destructive">{$t('webhooks.deliveries.loadError')}</p>
									{:else if deliveryPanel.items.length === 0}
										<p class="text-xs text-muted-foreground">{$t('webhooks.deliveries.empty')}</p>
									{:else}
										<table class="w-full text-xs">
											<thead>
												<tr class="text-left text-muted-foreground">
													<th class="py-1 pr-4 font-medium">{$t('webhooks.deliveries.event')}</th>
													<th class="py-1 pr-4 font-medium">{$t('webhooks.deliveries.status')}</th>
													<th class="py-1 pr-4 font-medium">{$t('webhooks.deliveries.http')}</th>
													<th class="py-1 pr-4 font-medium">{$t('webhooks.deliveries.attempts')}</th>
													<th class="py-1 font-medium">{$t('webhooks.deliveries.lastAttempt')}</th>
												</tr>
											</thead>
											<tbody class="divide-y divide-border/50">
												{#each deliveryPanel.items as d}
													<tr>
														<td class="py-1 pr-4 font-mono">{d.event}</td>
														<td class="py-1 pr-4">
															<span class={d.status === 'success' ? 'text-green-700' : d.status === 'failed' ? 'text-destructive' : 'text-muted-foreground'}>{d.status}</span>
														</td>
														<td class="py-1 pr-4">{d.response_status ?? $t('common.emDash')}</td>
														<td class="py-1 pr-4">{d.attempt_count}</td>
														<td class="py-1 text-muted-foreground">{d.last_attempted_at ? new Date(d.last_attempted_at).toLocaleString(localeTag()) : $t('common.emDash')}</td>
													</tr>
												{/each}
											</tbody>
										</table>
									{/if}
								</td>
							</tr>
						{/if}
					{/each}
				</Tooltip.Provider>
			</tbody>
		</table>
	</div>
{/if}
