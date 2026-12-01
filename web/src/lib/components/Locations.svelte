<script lang="ts">
	import { api } from '$lib/api';
	import { app } from '$lib/app.svelte';
	import { relative } from '$lib/format';
	import type { LocationSettings, RouterStatus } from '$lib/types';
	import { onMount } from 'svelte';
	import Confirm from './Confirm.svelte';
	import Icon from './Icon.svelte';

	// The places and the default's name are part of the settings, saved with the
	// page's Save button. The router connection is not: it belongs to this server
	// alone and is saved as soon as the router has answered to it.
	let { locations = $bindable() }: { locations: LocationSettings } = $props();

	let router = $state<RouterStatus | null>(null);
	let routerError = $state('');
	let url = $state('');
	let token = $state('');
	let insecure = $state(false);
	let saving = $state(false);
	let applying = $state(false);
	let removing = $state(false);
	let confirmRemove = $state(false);
	let filled = false;

	onMount(() => {
		void refresh();
		// Whether the router is answering changes by itself.
		const timer = setInterval(() => void refresh(), 15000);
		return () => clearInterval(timer);
	});

	async function refresh() {
		try {
			router = await api.routerStatus();
			routerError = '';
			// The fields start from what is saved, once: filling them again on every
			// refresh would overwrite what is being typed.
			if (!filled) {
				filled = true;
				url = router.url;
				insecure = router.insecure;
			}
		} catch (e) {
			routerError = e instanceof Error ? e.message : String(e);
		}
	}

	async function saveRouter() {
		saving = true;
		try {
			router = await api.setRouter(url.trim(), token, insecure);
			token = '';
			routerError = '';
			app.success('Connected to mini-net-man');
			// The first pass has not run yet; ask again when it has.
			setTimeout(() => void refresh(), 2500);
		} catch (e) {
			app.fail(e);
		} finally {
			saving = false;
		}
	}

	async function removeRouter() {
		removing = true;
		try {
			router = await api.removeRouter();
			url = '';
			insecure = false;
			confirmRemove = false;
			app.success('Router removed');
		} catch (e) {
			app.fail(e);
		} finally {
			removing = false;
		}
	}

	async function applyNow() {
		applying = true;
		try {
			router = await api.applyLocations();
			setTimeout(() => void refresh(), 2500);
			app.success('Checking the router now');
		} catch (e) {
			app.fail(e);
		} finally {
			applying = false;
		}
	}

	function add() {
		locations.items = [...locations.items, { label: '', list: '' }];
	}

	function remove(i: number) {
		locations.items = locations.items.filter((_, j) => j !== i);
	}

	// mini-net-man's rule for a list name, so a mistake shows as it is typed. The
	// server checks again, and is the one that decides.
	const listName = /^[A-Za-z][A-Za-z0-9_.-]{0,23}$/;
	let canSave = $derived(!!url.trim() && (!!token.trim() || !!router?.configured));
</script>

<section class="card p-4" id="locations">
	<h2 class="mb-1 text-sm font-semibold">Locations</h2>
	<p class="mb-4 text-xs" style="color: var(--text-muted)">
		Where customers' traffic can leave from. Each place is an address list in
		<a
			href="https://github.com/alirezasn3/mini-net-man"
			target="_blank"
			rel="noopener noreferrer"
			class="hover:underline"
			style="color: var(--primary)">mini-net-man</a
		>: a customer who chooses it has their address added to that list and taken out of the others,
		and mini-net-man's rules send it where you pointed them. A customer who has chosen nothing is in
		none of the lists, which is the default, and customers choose from their own page or with
		<span class="font-mono">/location</span> in Telegram.
	</p>

	<div class="mb-4 max-w-sm">
		<label class="label" for="default-location">The default is called</label>
		<input
			id="default-location"
			class="field"
			placeholder="Germany"
			maxlength="40"
			bind:value={locations.defaultLabel}
		/>
	</div>

	{#if locations.items.length > 0}
		<div class="mb-2 grid grid-cols-[1fr_1fr_auto] items-end gap-2 text-xs">
			<span class="label mb-0">Shown to customers as</span>
			<span class="label mb-0">mini-net-man address list</span>
			<span class="w-8"></span>
		</div>
	{/if}
	<div class="mb-3 space-y-2">
		{#each locations.items as item, i (item.key ?? `new-${i}`)}
			<div class="grid grid-cols-[1fr_1fr_auto] items-start gap-2">
				<input
					class="field"
					placeholder="USA"
					maxlength="40"
					aria-label="Location name"
					bind:value={item.label}
				/>
				<div>
					<input
						class="field font-mono text-xs"
						placeholder="usa"
						maxlength="24"
						aria-label="Address list"
						spellcheck="false"
						autocomplete="off"
						bind:value={item.list}
					/>
					{#if item.list && !listName.test(item.list)}
						<p class="mt-0.5 text-[11px]" style="color: var(--danger)">
							Start with a letter; letters, digits and _ - . only, at most 24.
						</p>
					{/if}
				</div>
				<button
					class="btn btn-ghost btn-icon"
					onclick={() => remove(i)}
					title="Remove this location"
					aria-label="Remove {item.label || 'this location'}"
				>
					<Icon name="trash" size={14} />
				</button>
			</div>
		{/each}
	</div>
	<div class="mb-1 flex flex-wrap items-center gap-3">
		<button class="btn btn-default btn-sm" onclick={add} disabled={locations.items.length >= 20}>
			<Icon name="plus" size={13} /> Add a location
		</button>
		<span class="text-[11px]" style="color: var(--text-faint)">
			Saved with the rest of this page. A customer who chose a place that is removed goes back to
			the default.
		</span>
	</div>

	<!-- This server's router -->
	<div class="mt-5 border-t pt-4" style="border-color: var(--border)">
		<h3 class="mb-1 text-xs font-semibold">This server's router</h3>
		<p class="mb-3 text-[11px]" style="color: var(--text-faint)">
			How this server reaches its own mini-net-man. Every server keeps its own router's lists in
			line, so on a master and its nodes, set it on each server whose router should follow. Use a
			token that can change address lists, made in mini-net-man under Settings → API tokens.
		</p>

		<div class="mb-3 rounded-md px-3 py-2.5 text-xs" style="background: var(--surface-2)">
			{#if routerError}
				<span style="color: var(--danger)">{routerError}</span>
			{:else if !router}
				<span style="color: var(--text-muted)">Checking…</span>
			{:else if !router.configured}
				<span style="color: var(--text-muted)">
					Not connected. Choices are saved, but no router changes until one is connected here.
				</span>
			{:else}
				<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
					<span
						class="inline-block h-1.5 w-1.5 rounded-full"
						style="background: {router.healthy
							? 'var(--success)'
							: router.error
								? 'var(--danger)'
								: 'var(--warning)'}"
					></span>
					<span class="font-mono" style="color: var(--text)">{router.url}</span>
					<span style="color: var(--text-muted)">
						{#if router.healthy}
							in line · {router.peers} customer{router.peers === 1 ? '' : 's'} placed · checked {relative(
								router.lastOkAt
							)}
						{:else if router.error}
							not in line
						{:else}
							connecting…
						{/if}
					</span>
				</div>
				{#if router.error}
					<p class="mt-1.5" style="color: var(--danger)">{router.error}</p>
				{/if}
			{/if}
		</div>

		<div class="grid gap-3 sm:grid-cols-2">
			<div>
				<label class="label" for="router-url">Address</label>
				<input
					id="router-url"
					class="field font-mono text-xs"
					placeholder="http://127.0.0.1:8080"
					spellcheck="false"
					autocomplete="off"
					bind:value={url}
				/>
			</div>
			<div>
				<label class="label" for="router-token">
					{router?.configured ? 'Replace the token' : 'API token'}
				</label>
				<input
					id="router-token"
					class="field font-mono text-xs"
					type="password"
					autocomplete="new-password"
					spellcheck="false"
					placeholder={router?.configured ? 'leave empty to keep the current one' : 'mnm_…'}
					bind:value={token}
					onkeydown={(e) => e.key === 'Enter' && canSave && !saving && saveRouter()}
				/>
			</div>
		</div>
		<label class="mt-2 flex cursor-pointer items-center gap-2 text-xs">
			<input type="checkbox" class="accent-[var(--primary)]" bind:checked={insecure} />
			Do not check its certificate, for an address with a self-signed one
		</label>
		<p class="mt-1 text-[11px]" style="color: var(--text-faint)">
			Saved straight away, once the router has answered. The token is never shown again, and is not
			copied to other servers. mini-net-man only answers addresses in its Allowed client IPs, so add
			this server's there.
		</p>

		<div class="mt-3 flex flex-wrap gap-2">
			<button class="btn btn-primary btn-sm" onclick={saveRouter} disabled={saving || !canSave}>
				{saving ? 'Checking…' : 'Save connection'}
			</button>
			{#if router?.configured}
				<button class="btn btn-default btn-sm" onclick={applyNow} disabled={applying}>
					<Icon name="refresh" size={13} /> Check the router now
				</button>
				<button class="btn btn-ghost btn-sm" onclick={() => (confirmRemove = true)}>Remove</button>
			{/if}
		</div>
	</div>
</section>

<Confirm
	open={confirmRemove}
	title="Remove the router connection?"
	message="This server stops keeping the router's lists in line. Entries already made stay where they are, since there is no longer a way to take them out."
	confirmLabel="Remove"
	danger
	busy={removing}
	onconfirm={removeRouter}
	oncancel={() => (confirmRemove = false)}
/>
