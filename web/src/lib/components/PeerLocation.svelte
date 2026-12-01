<script lang="ts">
	import { api } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { locations } from '$lib/locations.svelte';
	import type { Peer } from '$lib/types';
	import { onMount } from 'svelte';

	let { peer }: { peer: Peer } = $props();

	let view = $derived(locations.view);
	let busy = $state(false);
	// What was just asked for, shown until the list the page polls has caught up,
	// so the choice does not jump back for a second after it is made.
	let asked = $state<{ id: string; key: string } | null>(null);

	onMount(() => void locations.load());

	// What the peer is in: the location it chose, or the default if it never chose,
	// chose the default, or chose one that has since been taken away.
	let chosen = $derived.by(() => {
		if (asked && asked.id === peer.id) return asked.key;
		const known = view?.locations.some((l) => l.key === peer.location);
		return known ? peer.location : (view?.defaultKey ?? 'default');
	});

	$effect(() => {
		if (asked && asked.id === peer.id && peer.location === asked.key) asked = null;
	});

	async function choose(key: string) {
		asked = { id: peer.id, key };
		busy = true;
		try {
			await api.setPeerLocation(peer.id, key);
			app.success(`Location set to ${locations.label(key)}`);
		} catch (e) {
			asked = null;
			app.fail(e);
		} finally {
			busy = false;
		}
	}
</script>

<!-- Nothing at all when there is nothing to choose between. -->
{#if view && view.locations.length > 0}
	<div>
		<label class="label mb-1" for="peer-location">Location</label>
		<select
			id="peer-location"
			class="field"
			value={chosen}
			onchange={(e) => void choose(e.currentTarget.value)}
			disabled={busy}
		>
			<option value={view.defaultKey}>{view.defaultLabel}</option>
			{#each view.locations as place (place.key)}
				<option value={place.key}>{place.label}</option>
			{/each}
		</select>
		<p class="mt-1 text-[11px]" style="color: var(--text-faint)">
			Where this connection's traffic leaves from. A change takes effect within a few seconds.
		</p>
	</div>
{/if}
