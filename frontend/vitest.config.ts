import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import { playwright } from '@vitest/browser-playwright';
import { fileURLToPath } from 'node:url';

// Standalone Vitest config (NOT the app's vite.config.ts — we use the bare
// svelte() plugin instead of sveltekit() so components mount in isolation, with
// the Tailwind plugin active so app.css compiles real utilities into the test
// page. This is what lets us assert *computed styles* in a real browser, which
// is the only thing that catches a missing/wrong @custom-variant.
export default defineConfig({
	plugins: [tailwindcss(), svelte()],
	// Browser tests can mount Lucide icons immediately; prebundle before page load
	// so Vite does not reload an already running Svelte test.
	optimizeDeps: { include: ['@lucide/svelte'] },
	resolve: {
		alias: {
			$lib: fileURLToPath(new URL('./src/lib', import.meta.url)),
			'$app/navigation': fileURLToPath(new URL('./src/test-sveltekit.ts', import.meta.url)),
			'$app/paths': fileURLToPath(new URL('./src/test-sveltekit.ts', import.meta.url)),
			'$app/stores': fileURLToPath(new URL('./src/test-sveltekit.ts', import.meta.url))
		}
	},
	test: {
		setupFiles: ['./src/test-setup.ts'],
		include: ['src/**/*.{test,spec}.{js,ts}'],
		exclude: ['src/lib/i18n/catalog.test.ts'],
		browser: {
			enabled: true,
			provider: playwright(),
			headless: true,
			instances: [{ browser: 'chromium' }]
		}
	}
});
