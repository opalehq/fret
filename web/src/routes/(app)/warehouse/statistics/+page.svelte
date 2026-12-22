<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import {
		api,
		ApiError,
		type DeliveryCount,
		type FileView,
		type Statistics,
		type StatsPeriod
	} from '#lib/api.ts';
	import { bytes, NONE } from '#lib/format.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { live } from '#lib/live.svelte.ts';
	import { t, tParts, type Key } from '#lib/i18n/index.svelte.ts';
	import { carrierTitle } from '#lib/carriers.svelte.ts';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';
	import WarehouseViews from '#lib/components/WarehouseViews.svelte';
	import DeliveryChart from '#lib/components/DeliveryChart.svelte';

	// What was delivered over time, by carrier and by forwarder. The figures come from the delivery
	// log: they stay when a shipment leaves the register.

	const periods: StatsPeriod[] = ['30d', '1y', 'all'];
	let period = $state<StatsPeriod>('30d');
	let stats = $state<Statistics | null>(null);
	let loading = $state(false);
	let error = $state('');
	let seq = 0;

	async function load() {
		const mine = ++seq;
		loading = true;
		error = '';
		try {
			const res = await api.get<Statistics>(`/warehouse/statistics?period=${period}`);
			if (mine === seq) stats = res;
		} catch (err) {
			if (mine === seq) error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			if (mine === seq) loading = false;
		}
	}

	onMount(() => {
		load();
		// A parcel delivered meanwhile counts at once; several in a row are read together.
		let timer: ReturnType<typeof setTimeout> | undefined;
		const stops = [
			live.on('file.updated', (f) => {
				if ((f as FileView).status !== 'finished') return;
				clearTimeout(timer);
				timer = setTimeout(load, 1000);
			}),
			live.on('hello', () => load())
		];
		return () => {
			clearTimeout(timer);
			stops.forEach((s) => s());
		};
	});

	// The first rows, then the rest together: direct links can come from many domains.
	const ROWS = 8;
	function rows(counts: DeliveryCount[], name: (n: string) => string) {
		const cut = counts.length > ROWS + 1 ? ROWS : counts.length;
		const out = counts.slice(0, cut).map((c) => ({ ...c, name: name(c.name) }));
		const rest = counts.slice(cut);
		if (rest.length) {
			out.push({
				name: t('stats.others', { n: rest.length }),
				parcels: rest.reduce((n, c) => n + c.parcels, 0),
				bytes: rest.reduce((n, c) => n + c.bytes, 0)
			});
		}
		return out;
	}
	const lists = $derived(
		stats
			? [
					{
						title: t('stats.byCarrier'),
						rows: rows(stats.carriers, (n) => carrierTitle(n) || NONE)
					},
					{
						title: t('stats.byForwarder'),
						rows: rows(stats.forwarders, (n) => n || t('stats.noForwarder'))
					}
				]
			: []
	);
	const leadParts = $derived(
		stats
			? tParts(`stats.lead.${stats.period}` as Key, { bytes: bytes(stats.bytes) }, ['bytes'])
			: []
	);
</script>

<svelte:head><title>{t('stats.title')} · Fret</title></svelte:head>

<WarehouseViews />

{#if error}<p class="alert" role="alert">{error}</p>{/if}

{#if stats && !stats.first}
	<section class="empty">
		<h1 class="display">{t('stats.empty')}.</h1>
		<p>{t('stats.emptyHint')}</p>
		<a class="btn" href={resolve('/(app)')}>{t('nav.dock')}</a>
	</section>
{:else if stats}
	<ScreenTitle
		title={t('dock.parcels', { n: stats.parcels })}
		muted={t('stats.titleTail', { n: stats.parcels })}
	>
		{#snippet lead()}
			{#each leadParts as part, i (i)}{#if part.fig}<span class="fig">{part.text}</span
					>{:else}{part.text}{/if}{/each}
		{/snippet}
	</ScreenTitle>
	<div class="periods" role="radiogroup" aria-label={t('stats.period')}>
		{#each periods as p (p)}
			<button
				type="button"
				role="radio"
				aria-checked={period === p}
				onclick={() => {
					period = p;
					load();
				}}>{t(`stats.period.${p}` as Key)}</button
			>
		{/each}
	</div>
{/if}

{#if stats && stats.parcels > 0}
	<div class="figures" class:loading>
		<DeliveryChart
			buckets={stats.buckets}
			unit={stats.unit}
			label={t(`stats.per.${stats.unit}` as Key)}
		/>
		<div class="lists">
			{#each lists as list (list.title)}
				<section>
					<h2 class="caps">{list.title}</h2>
					<dl class="sheet">
						{#each list.rows as row (row.name)}
							<div>
								<dt>{row.name}</dt>
								<dd>{t('dock.parcels', { n: row.parcels })} · {bytes(row.bytes)}</dd>
							</div>
						{/each}
					</dl>
				</section>
			{/each}
		</div>
	</div>
{/if}

<style>
	.empty {
		flex: 1;
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		justify-content: center;
		gap: 14px;
		padding: 64px 0;
	}
	.empty h1 {
		margin: 0;
		font-size: var(--fs-display);
		line-height: 1.04;
		letter-spacing: -0.04em;
	}
	.empty p {
		margin: 0 0 10px;
		color: var(--text-2);
		font-size: 17px;
		line-height: 24px;
		max-width: 52ch;
	}
	.periods {
		display: flex;
		gap: 18px;
	}
	.periods button {
		border: 0;
		background: none;
		padding: 0;
		font: 600 15px var(--font-body);
		letter-spacing: -0.01em;
		color: var(--text-3);
		cursor: pointer;
	}
	.periods button:hover {
		color: var(--text-2);
	}
	.periods button[aria-checked='true'] {
		color: var(--text);
	}
	.figures {
		display: flex;
		flex-direction: column;
		gap: 40px;
		max-width: 1120px;
		transition: opacity 0.12s;
	}
	.figures.loading {
		opacity: 0.6;
	}
	.lists {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 320px), 1fr));
		gap: 32px 56px;
	}
	.lists h2 {
		margin: 0 0 14px;
	}
	.lists dt {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.lists dd {
		flex: none;
		max-width: none;
	}
</style>
