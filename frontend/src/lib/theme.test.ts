import { describe, test, expect, afterEach, vi } from 'vitest';
import { render, cleanup } from 'vitest-browser-svelte';
import { flushSync } from 'svelte';
import { theme, initTheme, setTheme, STORAGE_KEY } from '$lib/theme.svelte';
import ThemeToggle from '$lib/components/theme-toggle.svelte';

// A controllable `prefers-color-scheme: dark`, so the "OS setting" can be flipped
// mid-test. Every other query goes to the real matchMedia.
function fakeSystem(dark: boolean) {
	const listeners = new Set<() => void>();
	const real = window.matchMedia.bind(window);
	vi.spyOn(window, 'matchMedia').mockImplementation((q: string) => {
		if (q !== '(prefers-color-scheme: dark)') return real(q);
		return {
			media: q,
			get matches() {
				return dark;
			},
			addEventListener: (_: string, f: () => void) => listeners.add(f),
			removeEventListener: (_: string, f: () => void) => listeners.delete(f)
		} as unknown as MediaQueryList;
	});
	return {
		set(next: boolean) {
			dark = next;
			listeners.forEach((f) => f());
		}
	};
}

const root = document.documentElement;
let dispose: (() => void) | undefined;

afterEach(() => {
	dispose?.();
	dispose = undefined;
	cleanup();
	localStorage.removeItem(STORAGE_KEY);
	root.classList.remove('dark');
	root.style.colorScheme = '';
	// Drop any own-property override so the prototype's startViewTransition shows again.
	delete (document as { startViewTransition?: unknown }).startViewTransition;
	vi.restoreAllMocks();
});

describe('theme', () => {
	test('defaults to the browser preference when nothing is saved', () => {
		fakeSystem(true);
		dispose = initTheme();
		expect(theme.current).toBe('dark');
		expect(root.classList.contains('dark')).toBe(true);
		expect(root.style.colorScheme).toBe('dark');
		expect(localStorage.getItem(STORAGE_KEY)).toBeNull();
	});

	test('follows the OS live until the user picks', () => {
		const os = fakeSystem(false);
		dispose = initTheme();
		expect(theme.current).toBe('light');
		os.set(true);
		expect(theme.current).toBe('dark');
		expect(root.classList.contains('dark')).toBe(true);
	});

	test('a saved choice beats the OS, including later OS changes', () => {
		localStorage.setItem(STORAGE_KEY, 'light');
		const os = fakeSystem(true);
		dispose = initTheme();
		expect(theme.current).toBe('light');
		os.set(false);
		os.set(true);
		expect(theme.current).toBe('light');
		expect(root.classList.contains('dark')).toBe(false);
	});

	test('setTheme applies and persists the choice', () => {
		fakeSystem(false);
		dispose = initTheme();
		setTheme('dark');
		expect(theme.current).toBe('dark');
		expect(root.classList.contains('dark')).toBe(true);
		expect(localStorage.getItem(STORAGE_KEY)).toBe('dark');
	});

	test('a garbage stored value falls back to the OS', () => {
		localStorage.setItem(STORAGE_KEY, 'purple');
		fakeSystem(true);
		dispose = initTheme();
		expect(theme.current).toBe('dark');
	});

	test('the sidebar toggle flips the theme and saves it', async () => {
		fakeSystem(false);
		dispose = initTheme();
		// Take the instant path. This test is about state, not the reveal animation, and a
		// View Transition started inside Vitest's tester iframe drops the browser connection
		// (the same code runs fine in a normal page and in a plain iframe).
		Object.defineProperty(document, 'startViewTransition', { value: undefined, configurable: true });
		const { container } = await render(ThemeToggle, {});
		const sw = container.querySelector<HTMLElement>('[data-slot="switch"]')!;
		expect(sw.getAttribute('data-state')).toBe('unchecked');

		sw.click();
		flushSync();
		await vi.waitFor(() => expect(theme.current).toBe('dark'));
		expect(localStorage.getItem(STORAGE_KEY)).toBe('dark');
		expect(sw.getAttribute('data-state')).toBe('checked');

		// The label is part of the hit area, not just the switch.
		container.querySelector<HTMLElement>('label')!.click();
		await vi.waitFor(() => expect(theme.current).toBe('light'));
		expect(localStorage.getItem(STORAGE_KEY)).toBe('light');
	});
});

// app.css flips the light status tints (bg-amber-50, text-green-700, …) under `.dark`.
// If that remap stopped applying, the callouts would render as glaring pale boxes with
// dark text on the dark theme, and nothing else would notice.
describe('dark status tints', () => {
	function probe(cls: string) {
		const el = document.createElement('div');
		el.className = cls;
		document.body.appendChild(el);
		const s = getComputedStyle(el);
		const out = { bg: s.backgroundColor, color: s.color };
		el.remove();
		return out;
	}

	test('pale surfaces and dark text invert under .dark', () => {
		const light = probe('bg-amber-50 text-amber-800');
		root.classList.add('dark');
		const dark = probe('bg-amber-50 text-amber-800');
		expect(dark.bg).not.toBe(light.bg);
		expect(dark.color).not.toBe(light.color);
		// The dark surface is a translucent tint, not an opaque pale fill.
		expect(dark.bg).toMatch(/\/ 0\.\d+\)|, 0\.\d+\)$/);
	});
});
