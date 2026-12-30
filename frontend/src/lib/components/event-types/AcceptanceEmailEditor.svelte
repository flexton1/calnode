<script lang="ts">
	import { BoldIcon, ImagePlusIcon, ItalicIcon, Link2Icon, ListIcon, ListOrderedIcon, UnderlineIcon } from '@lucide/svelte';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { t, tr } from '$lib/i18n';
	import {
		IMAGE_TYPES, MAX_IMAGES, MAX_IMAGE_BYTES, MAX_IMAGE_TOTAL,
		emailImages, emailLink, parseEmailContent, richEmailMarkup
	} from './acceptance-email-content';

	let { html = $bindable(), text = $bindable(), readingPhotos = $bindable(false) }: {
		html: string;
		text: string;
		readingPhotos?: boolean;
	} = $props();

	let editor: HTMLDivElement | undefined = $state();
	let picker: HTMLInputElement | undefined = $state();
	let linkInput: HTMLInputElement | null = $state(null);
	let rendered: { html: string; text: string } | undefined;
	let range: Range | null = null;
	let active = $state<string[]>([]);
	let linkOpen = $state(false);
	let linkValue = $state('');
	let selectedPhoto: HTMLImageElement | null = $state(null);
	let status = $state('');

	const formats = $derived([
		{ command: 'bold', label: $t('eventTypeEditor.acceptance.editor.bold'), icon: BoldIcon },
		{ command: 'italic', label: $t('eventTypeEditor.acceptance.editor.italic'), icon: ItalicIcon },
		{ command: 'underline', label: $t('eventTypeEditor.acceptance.editor.underline'), icon: UnderlineIcon },
		{ command: 'insertUnorderedList', label: $t('eventTypeEditor.acceptance.editor.bullets'), icon: ListIcon },
		{ command: 'insertOrderedList', label: $t('eventTypeEditor.acceptance.editor.numbering'), icon: ListOrderedIcon }
	]);

	$effect(() => {
		const value = { html, text };
		if (!editor || (rendered?.html === value.html && rendered.text === value.text)) return;
		if (value.html) {
			editor.replaceChildren(...parseEmailContent(value.html).output.childNodes);
		} else if (value.text) {
			const lines = value.text.split(/\r\n?|\n/);
			editor.replaceChildren(...lines.flatMap((line, index) => index ? [document.createElement('br'), line] : [line]));
		} else {
			editor.replaceChildren();
		}
		rendered = value;
		range = null;
		selectedPhoto = null;
	});

	$effect(() => {
		if (linkOpen) linkInput?.focus();
	});

	function syncValue() {
		if (!editor) return;
		const plain = editor.innerText.replaceAll('\u00a0', ' ').trim();
		const markup = richEmailMarkup(editor);
		rendered = { html: markup, text: plain };
		html = markup;
		text = plain;
		if (selectedPhoto && !editor.contains(selectedPhoto)) selectedPhoto = null;
	}

	function inEditor(selection: Range | null | undefined) {
		return selection && editor?.contains(selection.startContainer) && editor.contains(selection.endContainer);
	}

	function rememberSelection() {
		const selection = document.getSelection();
		const current = selection?.rangeCount ? selection.getRangeAt(0) : null;
		if (!inEditor(current) || !current) return;
		range = current.cloneRange();
		active = formats.filter(({ command }) => document.queryCommandState(command)).map(({ command }) => command);
	}

	function focusEditor(at = range) {
		if (!editor) return;
		editor.focus();
		const selection = document.getSelection();
		if (!selection) return;
		const next = at && inEditor(at) ? at : document.createRange();
		if (next !== at) {
			next.selectNodeContents(editor);
			next.collapse(false);
		}
		selection.removeAllRanges();
		selection.addRange(next);
	}

	function edit(command: string, value = '', at = range) {
		focusEditor(at);
		// The native edit command preserves the browser's selection and undo history.
		document.execCommand(command, false, value);
		syncValue();
		rememberSelection();
	}

	function openLink() {
		linkValue = '';
		status = '';
		linkOpen = true;
	}

	function insertLink() {
		const href = emailLink(linkValue.trim());
		if (!href) {
			status = tr('eventTypeEditor.acceptance.editor.linkError');
			return;
		}
		if (range && inEditor(range) && !range.collapsed) {
			edit('createLink', href);
		} else {
			const link = document.createElement('a');
			link.setAttribute('href', href);
			link.textContent = href;
			edit('insertHTML', link.outerHTML);
		}
		linkOpen = false;
		status = '';
	}

	function readPhoto(file: File) {
		return new Promise<string>((resolve, reject) => {
			const reader = new FileReader();
			reader.onload = () => resolve(String(reader.result));
			reader.onerror = () => reject(reader.error);
			reader.onabort = () => reject(new Error('Image read aborted'));
			reader.readAsDataURL(file);
		});
	}

	async function addPhotos(files: File[], at = range) {
		if (!editor || !files.length || readingPhotos) return;
		const target = editor;
		const existing = emailImages(target);
		status = '';
		if (files.some((file) => !IMAGE_TYPES.includes(file.type) || file.size <= 0)) {
			status = tr('eventTypeEditor.acceptance.editor.photoTypeError');
			return;
		}
		if (files.some((file) => file.size > MAX_IMAGE_BYTES) || existing.count + files.length > MAX_IMAGES ||
			existing.bytes + files.reduce((total, file) => total + file.size, 0) > MAX_IMAGE_TOTAL) {
			status = tr('eventTypeEditor.acceptance.editor.photoSizeError');
			return;
		}
		readingPhotos = true;
		try {
			const photos = await Promise.all(files.map(async (file) => {
				const src = await readPhoto(file);
				const image = document.createElement('img');
				image.src = src;
				image.alt = '';
				await image.decode();
				return image.outerHTML;
			}));
			if (target.isConnected) edit('insertHTML', photos.join(''), at);
		} catch {
			status = tr('eventTypeEditor.acceptance.editor.photoReadError');
		} finally {
			readingPhotos = false;
		}
	}

	function paste(event: ClipboardEvent) {
		event.preventDefault();
		const data = event.clipboardData;
		if (!editor || !data || readingPhotos) return;
		rememberSelection();
		const files = Array.from(data.files);
		if (files.length) {
			void addPhotos(files);
			return;
		}
		status = '';
		const existing = emailImages(editor);
		const { output, imageOmitted } = parseEmailContent(data.getData('text/html'), {
			count: MAX_IMAGES - existing.count,
			bytes: MAX_IMAGE_TOTAL - existing.bytes
		});
		if (imageOmitted) status = tr('eventTypeEditor.acceptance.editor.pastePhotoError');
		if (output.hasChildNodes()) edit('insertHTML', output.innerHTML);
		else if (!imageOmitted) edit('insertText', data.getData('text/plain'));
	}

	function editorClick(event: MouseEvent) {
		const target = event.target;
		if (target instanceof Element && target.closest('a')) event.preventDefault();
		selectedPhoto = target instanceof HTMLImageElement ? target : null;
	}
</script>

<svelte:document onselectionchange={rememberSelection} />

<div class="overflow-hidden rounded-md border border-input bg-background focus-within:border-ring">
	<div role="group" aria-label={$t('eventTypeEditor.acceptance.editor.formatting')} class="flex flex-wrap items-center gap-1 border-b bg-muted/40 p-1.5">
		{#each formats as { command, label, icon: Icon } (command)}
			<Button variant={active.includes(command) ? 'secondary' : 'ghost'} size="icon-sm" aria-label={label} title={label}
				aria-pressed={active.includes(command)} onmousedown={(event) => event.preventDefault()} onclick={() => edit(command)}>
				<Icon />
			</Button>
		{/each}
		<Button variant="ghost" size="icon-sm" aria-label={$t('eventTypeEditor.acceptance.editor.link')}
			title={$t('eventTypeEditor.acceptance.editor.link')} aria-expanded={linkOpen}
			onmousedown={(event) => event.preventDefault()} onclick={openLink}>
			<Link2Icon />
		</Button>
		<Button variant="ghost" size="sm" disabled={readingPhotos} onmousedown={(event) => event.preventDefault()} onclick={() => picker?.click()}>
			<ImagePlusIcon />
			{readingPhotos ? $t('eventTypeEditor.acceptance.editor.readingPhotos') : $t('eventTypeEditor.acceptance.editor.addPhotos')}
		</Button>
		<input bind:this={picker} type="file" multiple accept={IMAGE_TYPES.join(',')} hidden onchange={(event) => {
			const input = event.currentTarget;
			void addPhotos(Array.from(input.files ?? []));
			input.value = '';
		}} />
	</div>
	{#if linkOpen}
		<div class="flex flex-wrap items-center gap-2 border-b p-2">
			<Label for="acceptance-note-link" class="text-xs">{$t('eventTypeEditor.acceptance.editor.linkAddress')}</Label>
			<Input id="acceptance-note-link" bind:ref={linkInput} class="h-7 min-w-40 flex-1" bind:value={linkValue} type="url" placeholder="https://"
				onkeydown={(event) => {
					if (event.key === 'Enter') { event.preventDefault(); insertLink(); }
					if (event.key === 'Escape') { linkOpen = false; status = ''; focusEditor(); }
				}} />
			<Button variant="outline" size="sm" onclick={insertLink}>{$t('eventTypeEditor.acceptance.editor.link')}</Button>
			<Button variant="ghost" size="sm" onclick={() => { linkOpen = false; status = ''; focusEditor(); }}>{$t('common.cancel')}</Button>
		</div>
	{/if}
	<!-- svelte-ignore a11y_click_events_have_key_events (clicking a photo reveals its optional controls; text editing remains keyboard accessible) -->
	<div bind:this={editor} class="relative min-h-32 whitespace-pre-wrap break-words p-3 text-sm outline-none empty:before:pointer-events-none empty:before:text-muted-foreground empty:before:content-[attr(data-placeholder)] [&_a]:text-primary [&_a]:underline [&_blockquote]:border-l-2 [&_blockquote]:pl-3 [&_img]:max-h-72 [&_img]:max-w-full [&_img]:cursor-pointer [&_img]:rounded [&_ol]:list-decimal [&_ol]:pl-6 [&_ul]:list-disc [&_ul]:pl-6"
		contenteditable="true" role="textbox" tabindex="0" aria-multiline="true"
		aria-label={$t('eventTypeEditor.notifications.notePlaceholder')}
		data-placeholder={$t('eventTypeEditor.notifications.notePlaceholder')}
		aria-describedby="acceptance-note-hint acceptance-photo-hint"
		oninput={syncValue} onpaste={paste} ondrop={(event) => event.preventDefault()} onclick={editorClick}></div>
	{#if selectedPhoto}
		<div class="flex flex-wrap items-center gap-2 border-t p-2">
			<Label for="acceptance-photo-description" class="text-xs">{$t('eventTypeEditor.acceptance.editor.photoDescription')}</Label>
			<Input id="acceptance-photo-description" class="h-7 min-w-40 flex-1" maxlength={200} value={selectedPhoto.alt}
				oninput={(event) => {
					if (selectedPhoto) selectedPhoto.alt = event.currentTarget.value;
					syncValue();
				}} />
			<Button variant="ghost" size="sm" onclick={() => {
				if (!selectedPhoto) return;
				const photoRange = document.createRange();
				photoRange.selectNode(selectedPhoto);
				edit('delete', '', photoRange);
			}}>{$t('eventTypeEditor.acceptance.editor.removePhoto')}</Button>
		</div>
	{/if}
</div>
<p id="acceptance-photo-hint" class="text-xs text-muted-foreground">{$t('eventTypeEditor.acceptance.editor.photoHint')}</p>
{#if status}<p class="text-xs text-destructive" role="alert">{status}</p>{/if}
