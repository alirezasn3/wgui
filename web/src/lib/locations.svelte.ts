import { api } from './api';
import type { LocationsView } from './types';

/**
 * What a customer can choose between and what the default is called, read once
 * and shared by every screen that offers the choice.
 */
class Locations {
	view = $state<LocationsView | null>(null);

	async load() {
		try {
			this.view = await api.locations();
		} catch {
			/* the choice is simply not offered until it can be read */
		}
	}

	/** What a key is called; anything unknown, never chosen, or removed is the default. */
	label(key: string): string {
		const v = this.view;
		return v?.locations.find((l) => l.key === key)?.label ?? v?.defaultLabel ?? '';
	}
}

export const locations = new Locations();
