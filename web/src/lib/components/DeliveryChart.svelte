<script lang="ts">
	import type { Statistics, StatsBucket } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import { i18n, t } from '#lib/i18n/index.svelte.ts';

	// Parcels delivered per day, month or year: one column each. Pointing at a column, or moving to it
	// with the arrow keys, gives its date, its parcels and their weight.
	let {
		buckets,
		unit,
		label
	}: { buckets: StatsBucket[]; unit: Statistics['unit']; label: string } = $props();

	let active = $state<number | null>(null);
	let focusable = $state(0); // the one column in the tab order, moved by the arrow keys
	let plot = $state<HTMLElement>();

	const last = $derived(buckets.length - 1);
	const shown = $derived(active !== null && active <= last ? active : null);
	const tabStop = $derived(Math.min(focusable, last));

	// Two round steps up to the highest column: 0, 5, 10 or 0, 60, 120.
	const step = $derived.by(() => {
		const half = Math.max(1, Math.max(0, ...buckets.map((b) => b.parcels)) / 2);
		const power = 10 ** Math.floor(Math.log10(half));
		return [1, 2, 3, 4, 5, 6, 8, 10].map((n) => n * power).find((n) => n >= half) ?? half;
	});
	const top = $derived(step * 2);
	const figure = (n: number) => n.toLocaleString(i18n.locale);

	// A bucket starts on a calendar day of the server: shown as is, whatever the browser's time zone.
	function date(b: StatsBucket, options: Intl.DateTimeFormatOptions): string {
		return new Date(`${b.start}T00:00:00Z`).toLocaleDateString(i18n.locale, {
			...options,
			timeZone: 'UTC'
		});
	}
	const full = (b: StatsBucket) =>
		unit === 'day'
			? date(b, { weekday: 'long', day: 'numeric', month: 'long' })
			: unit === 'month'
				? date(b, { month: 'long', year: 'numeric' })
				: date(b, { year: 'numeric' });
	const short = (b: StatsBucket) =>
		unit === 'day'
			? date(b, { day: 'numeric', month: 'short' })
			: unit === 'month'
				? date(b, buckets.length > 12 ? { month: 'short', year: '2-digit' } : { month: 'short' })
				: date(b, { year: 'numeric' });
	// At most six dates under the columns, the last one always there.
	const every = $derived(Math.max(1, Math.ceil(buckets.length / 6)));
	const labelled = (i: number) => (last - i) % every === 0;
	const spare = (i: number) => (last - i) % (every * 2) !== 0; // left out on a phone

	function onKey(e: KeyboardEvent, i: number) {
		const to = { ArrowLeft: i - 1, ArrowRight: i + 1, Home: 0, End: last }[e.key];
		if (to === undefined) return;
		e.preventDefault();
		focusable = Math.min(last, Math.max(0, to));
		plot?.querySelectorAll('button')[focusable]?.focus();
	}
</script>

<figure>
	<figcaption class="caps">{label}</figcaption>
	<div class="frame">
		<div class="scale mono" aria-hidden="true">
			{#each [top, step, 0] as n (n)}<span>{figure(n)}</span>{/each}
		</div>
		<div class="plot" role="group" aria-label={label} bind:this={plot}>
			{#each buckets as b, i (b.start)}
				<button
					type="button"
					class:shown={i === shown}
					tabindex={i === tabStop ? 0 : -1}
					aria-label="{full(b)}: {t('dock.parcels', { n: b.parcels })}, {bytes(b.bytes)}"
					onpointerenter={() => (active = i)}
					onpointerleave={() => (active = null)}
					onfocus={() => {
						active = i;
						focusable = i;
					}}
					onblur={() => (active = null)}
					onkeydown={(e) => onKey(e, i)}
				>
					<i style:height="{(b.parcels / top) * 100}%"></i>
					{#if labelled(i)}<span
							class="date mono"
							class:end={i === last}
							class:spare={spare(i)}
							aria-hidden="true">{short(b)}</span
						>{/if}
				</button>
			{/each}
			{#if shown !== null}
				{@const b = buckets[shown]}
				{@const at = (shown + 0.5) / buckets.length}
				<div
					class="tip"
					aria-hidden="true"
					style:left="{at * 100}%"
					style:transform="translateX({-at * 100}%)"
				>
					<b>{t('dock.parcels', { n: b.parcels })}</b>
					<span class="mono">{bytes(b.bytes)}</span>
					<span>{full(b)}</span>
				</div>
			{/if}
		</div>
	</div>
</figure>

<style>
	figure {
		margin: 0;
	}
	figcaption {
		margin-bottom: 44px; /* room for the readout above the highest column */
	}
	.frame {
		display: flex;
		gap: 12px;
		height: 220px;
		margin-bottom: 28px;
	}
	.scale {
		display: flex;
		flex-direction: column;
		justify-content: space-between;
		align-items: flex-end;
		margin: -8px 0;
		font-size: 12px;
		line-height: 16px;
		color: var(--text-3);
	}
	.plot {
		position: relative;
		flex: 1;
		min-width: 0;
		display: flex;
		background:
			linear-gradient(var(--line), var(--line)) top / 100% 1px no-repeat,
			linear-gradient(var(--line), var(--line)) center / 100% 1px no-repeat,
			linear-gradient(var(--line-2), var(--line-2)) bottom / 100% 1px no-repeat;
	}
	button {
		position: relative;
		flex: 1;
		min-width: 0;
		padding: 0 1px;
		border: 0;
		background: none;
		display: flex;
		align-items: flex-end;
		justify-content: center;
	}
	button i {
		width: 100%;
		max-width: 24px;
		border-radius: 4px 4px 0 0;
		background: var(--text-3);
	}
	button.shown i {
		background: var(--text);
	}
	.date {
		position: absolute;
		top: calc(100% + 8px);
		left: 50%;
		transform: translateX(-50%);
		font-size: 12px;
		line-height: 16px;
		white-space: nowrap;
		color: var(--text-3);
	}
	.date.end {
		left: auto;
		right: 0;
		transform: none;
	}
	@media (max-width: 699px) {
		.date.spare {
			display: none;
		}
	}
	.tip {
		position: absolute;
		bottom: calc(100% + 10px);
		display: flex;
		gap: 10px;
		align-items: baseline;
		white-space: nowrap;
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
		pointer-events: none;
	}
	.tip b {
		font-weight: 600;
		color: var(--text);
	}
</style>
