<script module lang="ts">
	import type { EventType } from '$lib/api';

	export type AcceptanceForm = {
		enabled: boolean;
		nudges: number[]; // minutes; the first from the booking, each later one from the nudge before
		cancel: boolean;
		cancelAfter: number; // minutes from the last nudge
		daytimeOnly: boolean;
		subject: string;
		message: string;
		messageHTML: string;
	};

	const DEFAULT_CANCEL_AFTER = 180;

	export function acceptanceForm(et?: EventType): AcceptanceForm {
		const cancelAfter = et?.acceptance_cancel_after_minutes ?? DEFAULT_CANCEL_AFTER;
		return {
			enabled: et?.acceptance_enabled ?? false,
			nudges: [...(et?.acceptance_nudge_minutes ?? [30, 180])],
			cancel: cancelAfter > 0,
			cancelAfter: cancelAfter || DEFAULT_CANCEL_AFTER,
			daytimeOnly: et?.acceptance_daytime_only ?? true,
			subject: et?.subj_acceptance ?? '',
			message: et?.msg_acceptance ?? '',
			messageHTML: et?.msg_acceptance_html ?? ''
		};
	}

	export function acceptancePatch(f: AcceptanceForm, saved: EventType) {
		const message = f.message.trim();
		const noteChanged = message !== (saved.msg_acceptance ?? '') || f.messageHTML !== (saved.msg_acceptance_html ?? '');
		return {
			acceptance_enabled: f.enabled,
			acceptance_nudge_minutes: f.nudges,
			acceptance_cancel_after_minutes: f.cancel ? f.cancelAfter : 0,
			acceptance_daytime_only: f.daytimeOnly,
			// '' clears it server-side (null would mean "leave unchanged").
			subj_acceptance: f.subject.trim(),
			...(noteChanged ? { msg_acceptance: message, msg_acceptance_html: f.messageHTML } : {})
		};
	}
</script>

<script lang="ts">
	import { base } from '$app/paths';
	import XIcon from '@lucide/svelte/icons/x';
	import { toast } from 'svelte-sonner';
	import { api } from '$lib/api';
	import { Button } from '$lib/components/ui/button';
	import { Checkbox } from '$lib/components/ui/checkbox';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Switch } from '$lib/components/ui/switch';
	import * as Select from '$lib/components/ui/select';
	import { t, tr } from '$lib/i18n';
	import LinkedText from '$lib/i18n/linked-text.svelte';
	import AcceptanceEmailEditor from './AcceptanceEmailEditor.svelte';

	let {
		form = $bindable(),
		readingPhotos = $bindable(false),
		slug,
		eventName,
		inviteDelivery,
		calendarProvider,
		emailReady,
		rsvpTrackingReady
	}: {
		form: AcceptanceForm;
		readingPhotos?: boolean;
		slug: string;
		eventName: string;
		inviteDelivery: EventType['invite_delivery'];
		/** The owner's calendar: '' when none is connected, undefined when unknown (an admin
		 *  editing someone else's event type). */
		calendarProvider: string | undefined;
		emailReady: boolean;
		rsvpTrackingReady: boolean;
	} = $props();

	const MAX_NUDGES = 5;
	const DELAYS = $derived([
		{ value: 15, label: $t('eventTypeEditor.acceptance.option.15') },
		{ value: 30, label: $t('eventTypeEditor.acceptance.option.30') },
		{ value: 60, label: $t('eventTypeEditor.acceptance.option.60') },
		{ value: 120, label: $t('eventTypeEditor.acceptance.option.120') },
		{ value: 180, label: $t('eventTypeEditor.acceptance.option.180') },
		{ value: 240, label: $t('eventTypeEditor.acceptance.option.240') },
		{ value: 360, label: $t('eventTypeEditor.acceptance.option.360') },
		{ value: 720, label: $t('eventTypeEditor.acceptance.option.720') },
		{ value: 1440, label: $t('eventTypeEditor.acceptance.option.1440') },
		{ value: 2880, label: $t('eventTypeEditor.acceptance.option.2880') }
	]);
	// The API takes any number of minutes, so a value outside the list still needs a label.
	const delayLabel = (minutes: number) =>
		DELAYS.find((d) => d.value === minutes)?.label ??
		$t('eventTypeEditor.acceptance.optionMinutes', { minutes });

	const unreadable = $derived(
		inviteDelivery === 'none' ||
			(inviteDelivery === 'calnode' && !rsvpTrackingReady) ||
			(inviteDelivery === 'calendar' &&
				calendarProvider !== undefined &&
				!['google', 'microsoft'].includes(calendarProvider))
	);

	let sending = $state(false);
	async function sendTest() {
		sending = true;
		try {
			await api.post(`/v1/event-types/${slug}/test-email`, { type: 'acceptance' });
			toast.success(tr('eventTypeEditor.notifications.testSent'));
		} catch (e) {
			toast.error(e instanceof Error ? e.message : String(e));
		} finally {
			sending = false;
		}
	}
</script>

{#snippet delaySelect(id: string, value: number, onChange: (minutes: number) => void)}
	<Select.Root type="single" value={String(value)} onValueChange={(v) => v && onChange(Number(v))}>
		<Select.Trigger {id} class="w-40 shrink-0">{delayLabel(value)}</Select.Trigger>
		<Select.Content>
			{#each DELAYS as d (d.value)}
				<Select.Item value={String(d.value)} label={d.label}>{d.label}</Select.Item>
			{/each}
		</Select.Content>
	</Select.Root>
{/snippet}

<div class="mb-8">
	<h2 class="mb-3 text-sm font-semibold uppercase tracking-wider text-muted-foreground">{$t('eventTypeEditor.acceptance.title')}</h2>
	<div class="space-y-6 rounded-lg border bg-card p-6">
		<div class="space-y-1.5">
			<div class="flex items-center gap-3">
				<Switch id="acceptance-enabled" bind:checked={form.enabled} />
				<Label for="acceptance-enabled" class="cursor-pointer">{$t('eventTypeEditor.acceptance.enable')}</Label>
			</div>
			<p class="text-xs text-muted-foreground">{$t('eventTypeEditor.acceptance.enableHint')}</p>
		</div>

		{#if form.enabled}
			{#if !emailReady}
				<p class="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
					<LinkedText
						text={$t('eventTypeEditor.acceptance.warnEmail')}
						links={{ email: { href: `${base}/settings/email`, text: $t('eventTypeEditor.acceptance.warnEmailLink'), class: 'underline' } }}
					/>
				</p>
			{:else if unreadable}
				<p class="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
					{$t('eventTypeEditor.acceptance.warnUnreadable')}
				</p>
			{/if}

			<div class="border-t pt-5">
				<p class="mb-1 text-sm font-medium">{$t('eventTypeEditor.acceptance.nudges')}</p>
				<p class="mb-3 text-xs text-muted-foreground">{$t('eventTypeEditor.acceptance.nudgesHint')}</p>
				<div class="space-y-2">
					{#each form.nudges as minutes, i}
						<div class="flex items-center gap-2">
							{@render delaySelect(`acceptance-nudge-${i}`, minutes, (v) => (form.nudges[i] = v))}
							<Label for="acceptance-nudge-{i}" class="font-normal text-muted-foreground">
								{i === 0 ? $t('eventTypeEditor.acceptance.afterBooking') : $t('eventTypeEditor.acceptance.afterPrevious')}
							</Label>
							{#if form.nudges.length > 1}
								<Button
									type="button"
									variant="ghost"
									size="icon"
									aria-label={$t('eventTypeEditor.acceptance.removeNudge')}
									onclick={() => (form.nudges = form.nudges.filter((_, idx) => idx !== i))}
								>
									<XIcon />
								</Button>
							{/if}
						</div>
					{/each}
					{#if form.nudges.length < MAX_NUDGES}
						<Button type="button" variant="outline" size="sm" onclick={() => (form.nudges = [...form.nudges, 180])}>
							{$t('eventTypeEditor.acceptance.addNudge')}
						</Button>
					{/if}
				</div>
			</div>

			<div class="space-y-1.5 border-t pt-5">
				<div class="flex items-center gap-2">
					<Checkbox id="acceptance-cancel" bind:checked={form.cancel} />
					<Label for="acceptance-cancel" class="cursor-pointer font-normal">{$t('eventTypeEditor.acceptance.cancel')}</Label>
				</div>
				{#if form.cancel}
					<div class="flex items-center gap-2 py-1">
						{@render delaySelect('acceptance-cancel-after', form.cancelAfter, (v) => (form.cancelAfter = v))}
						<Label for="acceptance-cancel-after" class="font-normal text-muted-foreground">{$t('eventTypeEditor.acceptance.cancelDelay')}</Label>
					</div>
					<p class="text-xs text-muted-foreground">{$t('eventTypeEditor.acceptance.cancelHint')}</p>
				{/if}
			</div>

			<div class="space-y-1.5 border-t pt-5">
				<div class="flex items-center gap-2">
					<Checkbox id="acceptance-daytime" bind:checked={form.daytimeOnly} />
					<Label for="acceptance-daytime" class="cursor-pointer font-normal">{$t('eventTypeEditor.acceptance.daytime')}</Label>
				</div>
				<p class="text-xs text-muted-foreground">{$t('eventTypeEditor.acceptance.daytimeHint')}</p>
			</div>

			<div class="space-y-3 border-t pt-5">
				<p class="text-sm font-medium">{$t('eventTypeEditor.acceptance.email')}</p>
				<div class="space-y-1.5">
					<Label for="acceptance-subject" class="text-xs text-muted-foreground">{$t('eventTypeEditor.notifications.subjectOptional')}</Label>
					<Input id="acceptance-subject" bind:value={form.subject} placeholder={$t('eventTypeEditor.acceptance.subjectPlaceholder', { name: eventName })} />
				</div>
				<div class="space-y-1.5">
					<AcceptanceEmailEditor bind:html={form.messageHTML} bind:text={form.message} bind:readingPhotos />
					<p id="acceptance-note-hint" class="text-xs text-muted-foreground">{$t('eventTypeEditor.acceptance.messageHint')}</p>
				</div>
				<div class="flex items-center gap-3">
				<Button type="button" variant="outline" size="sm" disabled={sending || readingPhotos || !emailReady} onclick={sendTest}>
						{sending ? $t('eventTypeEditor.notifications.sendingTest') : $t('eventTypeEditor.notifications.sendTest')}
					</Button>
					<span class="text-xs text-muted-foreground">{$t('eventTypeEditor.acceptance.testHint')}</span>
				</div>
				<p class="text-xs text-muted-foreground">
					<LinkedText
						text={$t('eventTypeEditor.acceptance.otherChannels')}
						links={{ webhooks: { href: `${base}/webhooks`, text: $t('eventTypeEditor.acceptance.otherChannelsLink'), class: 'underline' } }}
					/>
				</p>
			</div>
		{/if}
	</div>
</div>
