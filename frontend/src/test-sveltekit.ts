import { writable } from 'svelte/store';
import { vi } from 'vitest';

// Browser component tests mount outside SvelteKit's router and layout.
export const base = '';
export const page = writable({ params: {}, url: new URL('http://localhost') });
export const goto = vi.fn();
