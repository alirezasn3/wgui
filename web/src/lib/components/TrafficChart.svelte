<script lang="ts">
	import { poll } from '$lib/app.svelte';
	import { bytes } from '$lib/format';
	import type { TrafficSeries } from '$lib/types';
	import { untrack } from 'svelte';

	interface Props {
		/** Reads the series for a window's key. */
		load: (window: string) => Promise<TrafficSeries>;
		windows: { key: string; label: string }[];
		/** Which window to open on; the first by default. */
		initial?: string;
		/** What is being graphed: a different one starts over. */
		id: string;
		refreshMs?: number;
	}
	let { load, windows, initial, id, refreshMs = 30_000 }: Props = $props();

	let chosen = $state<string | null>(null);
	let windowKey = $derived(chosen ?? initial ?? windows[0].key);
	// Through a $derived, which tells the effect only when the value changes. The
	// prop itself is an expression over an object that is replaced on every poll,
	// so reading it directly would restart the effect each time with the same id.
	let who = $derived(id);
	let series = $state<TrafficSeries | null>(null);
	let failed = $state('');
	let hover = $state<number | null>(null);

	// Reloaded when the window or the thing graphed changes, and slowly after
	// that. `load` is *called* without being depended on: callers pass a closure
	// over objects that are replaced on every poll, and anything it reads while it
	// runs would otherwise restart this each time, blanking the graph and asking
	// the server again every second.
	$effect(() => {
		const key = windowKey;
		void who;
		series = null;
		failed = '';
		hover = null;
		let current = true;
		const stop = poll(async () => {
			try {
				const s = await untrack(() => load(key));
				if (current) {
					series = s;
					failed = '';
				}
			} catch (e) {
				if (current) failed = e instanceof Error ? e.message : String(e);
			}
		}, refreshMs);
		return () => {
			current = false;
			stop();
		};
	});

	const W = 600;
	const H = 120;

	let n = $derived(series?.tx.length ?? 0);
	let totals = $derived(
		series ? series.tx.map((t, i) => t + (series?.rx[i] ?? 0)) : ([] as number[])
	);
	let peak = $derived(Math.max(0, ...totals));
	let sumTx = $derived(series?.tx.reduce((a, b) => a + b, 0) ?? 0);
	let sumRx = $derived(series?.rx.reduce((a, b) => a + b, 0) ?? 0);

	function stepName(ms: number): string {
		const min = ms / 60_000;
		if (min < 60) return min === 1 ? 'minute' : `${min} minutes`;
		const h = min / 60;
		return h === 1 ? 'hour' : `${h} hours`;
	}

	function when(ms: number, withDate: boolean): string {
		const d = new Date(ms);
		const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
		const date = d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
		return withDate ? `${date}, ${time}` : time;
	}

	// A window of a day or less reads as times, longer ones as dates.
	let long = $derived(series ? series.step * n > 36 * 3_600_000 : false);
	let startLabel = $derived(
		series ? (long ? when(series.start, true).split(',')[0] : when(series.start, false)) : ''
	);

	function range(i: number): string {
		if (!series) return '';
		const from = series.start + i * series.step;
		const to = from + series.step;
		return `${when(from, true)} – ${when(to, from - (from % 86_400_000) !== to - (to % 86_400_000))}`;
	}

	function over(e: PointerEvent) {
		const box = (e.currentTarget as SVGElement).getBoundingClientRect();
		if (!n || !box.width) return;
		hover = Math.min(n - 1, Math.max(0, Math.floor(((e.clientX - box.left) / box.width) * n)));
	}

	let barW = $derived(n ? W / n : 0);
	let gap = $derived(n > 100 ? 0.4 : 1.2);
	const unit = (v: number) => (peak ? (v / peak) * (H - 4) : 0);
</script>

<div>
	<div class="mb-2 flex flex-wrap items-center justify-between gap-2">
		<div class="flex gap-1" role="group" aria-label="Window">
			{#each windows as w (w.key)}
				<button
					class="btn btn-sm {windowKey === w.key ? 'btn-default' : 'btn-ghost'}"
					aria-pressed={windowKey === w.key}
					onclick={() => (chosen = w.key)}
				>
					{w.label}
				</button>
			{/each}
		</div>
		<div class="flex gap-3 text-[11px]" style="color: var(--text-muted)">
			<span class="flex items-center gap-1">
				<span class="inline-block h-2 w-2 rounded-sm" style="background: var(--info)"></span>
				Download
			</span>
			<span class="flex items-center gap-1">
				<span class="inline-block h-2 w-2 rounded-sm" style="background: var(--warning)"></span>
				Upload
			</span>
		</div>
	</div>

	<div class="mb-1 h-4 text-xs tabular-nums" style="color: var(--text-muted)" aria-live="off">
		{#if series && hover !== null}
			<span style="color: var(--text-faint)">{range(hover)}</span>
			<span class="ml-2" style="color: var(--info)">↓ {bytes(series.tx[hover])}</span>
			<span class="ml-1" style="color: var(--warning)">↑ {bytes(series.rx[hover])}</span>
		{:else if series}
			In all <span style="color: var(--info)">↓ {bytes(sumTx)}</span>
			<span class="ml-1" style="color: var(--warning)">↑ {bytes(sumRx)}</span>
		{/if}
	</div>

	<div class="relative rounded-md" style="background: var(--surface-2)">
		{#if failed}
			<div
				class="flex h-[120px] items-center justify-center px-4 text-center text-xs"
				style="color: var(--danger)"
			>
				{failed}
			</div>
		{:else if !series}
			<div
				class="flex h-[120px] items-center justify-center text-xs"
				style="color: var(--text-faint)"
			>
				Loading…
			</div>
		{:else}
			<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
			<svg
				viewBox="0 0 {W} {H}"
				preserveAspectRatio="none"
				class="block h-[120px] w-full"
				role="img"
				aria-label="Traffic over the window: {bytes(sumTx)} downloaded, {bytes(sumRx)} uploaded"
				onpointermove={over}
				onpointerleave={() => (hover = null)}
			>
				{#if hover !== null}
					<rect x={hover * barW} y="0" width={barW} height={H} fill="var(--surface-3)" />
				{/if}
				{#each totals as _, i (i)}
					{@const down = unit(series.tx[i])}
					{@const up = unit(series.rx[i])}
					{#if down > 0}
						<rect
							x={i * barW + gap / 2}
							y={H - down}
							width={Math.max(barW - gap, 0.5)}
							height={down}
							fill="var(--info)"
						/>
					{/if}
					{#if up > 0}
						<rect
							x={i * barW + gap / 2}
							y={H - down - up}
							width={Math.max(barW - gap, 0.5)}
							height={up}
							fill="var(--warning)"
						/>
					{/if}
				{/each}
			</svg>
			{#if peak === 0}
				<div
					class="pointer-events-none absolute inset-0 flex items-center justify-center text-xs"
					style="color: var(--text-faint)"
				>
					Nothing carried in this window
				</div>
			{/if}
		{/if}
	</div>

	{#if series}
		<div
			class="mt-1 flex justify-between text-[10px] tabular-nums"
			style="color: var(--text-faint)"
		>
			<span>{startLabel}</span>
			{#if peak > 0}
				<span>busiest {stepName(series.step)}: {bytes(peak)}</span>
			{/if}
			<span>now</span>
		</div>
	{/if}
</div>
