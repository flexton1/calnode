import { flushSync } from 'svelte';

// Light/dark theme for the admin SPA.
//
// Default = the browser's `prefers-color-scheme`, followed live (an OS switch at sunset
// flips the app too). Once the user toggles, that choice is saved in localStorage and
// wins from then on, in every tab (the `storage` event keeps open tabs in step).
//
// The first paint is handled by an inline script in src/app.html, which reads the same
// key and sets `.dark` before any CSS paints, so a dark-mode user never sees a white
// flash. Keep STORAGE_KEY and the class/colorScheme logic in step with that script.

export type Theme = 'light' | 'dark';

export const STORAGE_KEY = 'calnode-theme';

export const theme = $state<{ current: Theme }>({ current: 'light' });

function storedTheme(): Theme | null {
	try {
		const v = localStorage.getItem(STORAGE_KEY);
		return v === 'light' || v === 'dark' ? v : null;
	} catch {
		// Storage can throw (privacy mode, blocked third-party storage).
		return null;
	}
}

function systemTheme(): Theme {
	return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

function apply(next: Theme) {
	const root = document.documentElement;
	root.classList.toggle('dark', next === 'dark');
	// Native widgets (scrollbars, date pickers, <select> popups, autofill) follow this.
	root.style.colorScheme = next;
	theme.current = next;
}

// Swap with every CSS transition suppressed, so `transition-colors` elements don't fade
// one by one at different speeds. Used when the animated reveal isn't available.
function applyInstantly(next: Theme) {
	const root = document.documentElement;
	root.classList.add('theme-switching');
	apply(next);
	flushSync();
	void root.offsetHeight; // commit styles with transitions off
	requestAnimationFrame(() => root.classList.remove('theme-switching'));
}

/** Read the current theme and keep it in sync with the OS and other tabs. Returns a cleanup. */
export function initTheme(): () => void {
	apply(storedTheme() ?? systemTheme());

	const media = window.matchMedia('(prefers-color-scheme: dark)');
	const onSystem = () => {
		if (storedTheme() === null) applyInstantly(systemTheme());
	};
	const onStorage = (e: StorageEvent) => {
		if (e.key === STORAGE_KEY || e.key === null) applyInstantly(storedTheme() ?? systemTheme());
	};
	media.addEventListener('change', onSystem);
	window.addEventListener('storage', onStorage);
	return () => {
		media.removeEventListener('change', onSystem);
		window.removeEventListener('storage', onStorage);
	};
}

/**
 * Switch to `next` and remember it. With `origin` (the toggle's on-screen position) the
 * new theme is revealed as a circle growing out of it, via the View Transitions API;
 * browsers without it, and users who prefer reduced motion, get an instant swap.
 */
export function setTheme(next: Theme, origin?: { x: number; y: number }) {
	try {
		localStorage.setItem(STORAGE_KEY, next);
	} catch {
		// Not persisted, but still applied for this page.
	}
	if (next === theme.current) return;

	const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
	if (!origin || reduceMotion || typeof document.startViewTransition !== 'function') {
		applyInstantly(next);
		return;
	}

	const root = document.documentElement;
	root.classList.add('theme-vt');
	const transition = document.startViewTransition(() => {
		apply(next);
		flushSync(); // the toggle's own icon/switch must be in the "after" snapshot
	});
	transition.ready
		.then(() => {
			const { x, y } = origin;
			const radius = Math.hypot(
				Math.max(x, window.innerWidth - x),
				Math.max(y, window.innerHeight - y)
			);
			root.animate(
				{ clipPath: [`circle(0px at ${x}px ${y}px)`, `circle(${radius}px at ${x}px ${y}px)`] },
				{
					duration: 520,
					easing: 'cubic-bezier(0.65, 0, 0.35, 1)',
					pseudoElement: '::view-transition-new(root)'
				}
			);
		})
		.catch(() => {});
	transition.finished.finally(() => root.classList.remove('theme-vt'));
}

export function toggleTheme(origin?: { x: number; y: number }) {
	setTheme(theme.current === 'dark' ? 'light' : 'dark', origin);
}
