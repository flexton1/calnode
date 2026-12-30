import { api, type EventTypeCategory } from '$lib/api';

export const eventTypeCategoriesPath = '/v1/event-type-categories';

export function createCategoryOptions() {
	let items = $state<EventTypeCategory[] | null>(null);
	let failed = $state(false);
	let request: AbortController | undefined;

	async function load() {
		if (request) return;
		const controller = new AbortController();
		request = controller;
		failed = false;
		try {
			const response = await api.get<{ items: EventTypeCategory[] }>(eventTypeCategoriesPath, controller.signal);
			if (!controller.signal.aborted) items = response.items;
		} catch {
			if (!controller.signal.aborted) failed = true;
		} finally {
			request = undefined;
		}
	}

	return {
		get items() { return items; },
		get failed() { return failed; },
		load,
		cancel: () => request?.abort()
	};
}
