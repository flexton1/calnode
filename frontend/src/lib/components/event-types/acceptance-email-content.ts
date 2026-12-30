export const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp'];
export const MAX_IMAGE_BYTES = 2 * 1024 * 1024;
export const MAX_IMAGE_TOTAL = 4 * 1024 * 1024;
export const MAX_IMAGES = 8;

const richTags = 'a,b,blockquote,del,em,h1,h2,h3,h4,i,img,li,ol,s,strike,strong,u,ul';
const allowedTags = new Set([...richTags.split(','), 'br', 'div', 'p']);
const dropTags = new Set(['embed', 'iframe', 'noscript', 'object', 'script', 'style', 'template']);
const htmlNamespace = 'http://www.w3.org/1999/xhtml';

export function emailLink(value: string): string | null {
	if (/\s/.test(value)) return null;
	if (!/^(https?:\/\/|mailto:)/i.test(value)) return null;
	try {
		const url = new URL(value);
		if (url.protocol === 'mailto:') return url.pathname ? value : null;
		return url.hostname ? value : null;
	} catch {
		return null;
	}
}

function imageBytes(source: string): number {
	const comma = source.indexOf(',');
	const dataType = source.slice(0, comma);
	if (!IMAGE_TYPES.some((type) => dataType === `data:${type};base64`)) return 0;
	const encoded = source.slice(comma + 1);
	const padding = encoded.endsWith('==') ? 2 : encoded.endsWith('=') ? 1 : 0;
	const bytes = (encoded.length * 3) / 4 - padding;
	if (encoded.length % 4 || bytes > MAX_IMAGE_BYTES || /[^A-Za-z0-9+/]/.test(encoded.slice(0, encoded.length - padding))) return 0;
	return bytes;
}

export function emailImages(container: ParentNode) {
	const images = Array.from(container.querySelectorAll('img'));
	return {
		count: images.length,
		bytes: images.reduce((total, img) => total + imageBytes(img.getAttribute('src') ?? ''), 0)
	};
}

// Build fresh nodes from the email allowlist before anything from storage or the clipboard
// enters the editor. In particular, pasted HTML must never load external image URLs.
export function cleanEmailContent(source: ParentNode, remaining = { count: MAX_IMAGES, bytes: MAX_IMAGE_TOTAL }) {
	const output = document.createElement('div');
	let imageOmitted = false;
	let { count, bytes } = remaining;

	function copy(node: Node, target: HTMLElement) {
		if (node.nodeType === Node.TEXT_NODE) {
			target.append(node.textContent ?? '');
			return;
		}
		if (node.nodeType !== Node.ELEMENT_NODE) return;
		const element = node as HTMLElement;
		const tag = element.localName;
		if (element.namespaceURI !== htmlNamespace || dropTags.has(tag)) return;
		let childTarget = target;
		if (tag === 'img') {
			const src = element.getAttribute('src') ?? '';
			const size = imageBytes(src);
			if (!size || count <= 0 || size > bytes) {
				imageOmitted = true;
				return;
			}
			const image = document.createElement('img');
			image.alt = element.getAttribute('alt') ?? '';
			image.src = src;
			target.append(image);
			count--;
			bytes -= size;
			return;
		}
		if (allowedTags.has(tag)) {
			const href = tag === 'a' ? emailLink(element.getAttribute('href') ?? '') : null;
			if (tag !== 'a' || href) {
				childTarget = document.createElement(tag);
				if (href) childTarget.setAttribute('href', href);
				target.append(childTarget);
			}
		}
		for (const node of element.childNodes) copy(node, childTarget);
	}

	for (const node of source.childNodes) copy(node, output);
	return { output, imageOmitted };
}

export function parseEmailContent(html: string, remaining?: { count: number; bytes: number }) {
	const template = document.createElement('template');
	template.innerHTML = html;
	return cleanEmailContent(template.content, remaining);
}

export function richEmailMarkup(editor: HTMLElement) {
	if (!editor.querySelector(richTags)) return '';
	return cleanEmailContent(editor).output.innerHTML;
}
