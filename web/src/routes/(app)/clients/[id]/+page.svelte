<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import {
		api,
		ApiError,
		type DownloadsResponse,
		type DownloadView,
		type FileView,
		type PackageView
	} from '#lib/api.ts';
	import { clientName } from '#lib/clients.svelte.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { bytes, day, NONE, pct, percent, speed } from '#lib/format.ts';
	import { i18n, t, tParts, type Key, type Part } from '#lib/i18n/index.svelte.ts';
	import { queue } from '#lib/queue.svelte.ts';
	import { useScene } from '#lib/scene.svelte.ts';
	import { stampsOf } from '#lib/stamps.ts';
	import type { Tone } from '#lib/statuses.ts';
	import DownloadDetails from '#lib/components/DownloadDetails.svelte';
	import ParcelScene from '#lib/components/ParcelScene.svelte';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';
	import ToneIcon from '#lib/components/ToneIcon.svelte';

	// What a client holds, whoever added it: the parcels of Fret and the rest, which can be taken
	// charge of.

	const REFRESH = 2000;
	const MAX_PER_GROUP = 50;

	const id = $derived(page.params.id ?? '');
	let data = $state<DownloadsResponse | null>(null);
	let notFound = $state(false);
	let error = $state('');
	let busy = $state(false);

	async function load() {
		const asked = id;
		try {
			const res = await api.get<DownloadsResponse>(
				`/clients/${encodeURIComponent(asked)}/downloads`
			);
			if (asked !== id) return;
			data = res;
			notFound = false;
		} catch (err) {
			if (asked !== id) return;
			if (err instanceof ApiError && err.status === 404) notFound = true;
			else error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		}
	}
	// Read again while the page is open and visible: Fret follows the client closely meanwhile.
	$effect(() => {
		void id;
		untrack(() => {
			data = null;
			void load();
		});
		const timer = setInterval(() => {
			if (!document.hidden) void load();
		}, REFRESH);
		return () => clearInterval(timer);
	});

	const name = $derived(data ? clientName(data.client) : '');
	const downloads = $derived(data?.downloads ?? []);
	const outside = $derived(downloads.filter((d) => !d.fileId));

	// Filters: whose downloads, and a text searched in their names.
	let only = $state<'all' | 'outside'>('all');
	let text = $state('');
	const shown = $derived.by(() => {
		const words = text.trim().toLocaleLowerCase(i18n.locale).split(/\s+/).filter(Boolean);
		return (only === 'all' ? downloads : outside).filter((d) => {
			const n = d.name.toLocaleLowerCase(i18n.locale);
			return words.every((w) => n.includes(w));
		});
	});

	const groupIds = ['active', 'stopped', 'complete'] as const;
	type Group = (typeof groupIds)[number];
	function groupOf(d: DownloadView): Group {
		if (d.state === 'seeding' || d.state === 'done') return 'complete';
		if (d.state === 'error') return 'stopped';
		if (d.state === 'paused') return d.complete ? 'complete' : 'stopped';
		return 'active';
	}
	const groups = $derived(
		groupIds
			.map((g) => ({
				id: g,
				list: shown
					.filter((d) => groupOf(d) === g)
					.sort((a, b) => b.addedAt.localeCompare(a.addedAt))
			}))
			.filter((g) => g.list.length)
	);

	let picked = $state<string | null>(null);
	// ?d= opens one download: its files, trackers and peers instead of the list.
	const opened = $derived(downloads.find((d) => d.id === page.url.searchParams.get('d')));
	const selected = $derived(opened ?? shown.find((d) => d.id === picked) ?? groups[0]?.list[0]);
	const here = $derived(resolve('/(app)/clients/[id]', { id }));
	const parcel = $derived(
		selected?.fileId ? queue.files.find((f) => f.id === selected.fileId) : undefined
	);
	const parcelPkg = $derived(
		parcel ? queue.packages.find((p) => p.id === parcel.packageId) : undefined
	);
	const number = (d: DownloadView) => `FR-${String(d.fileId).padStart(4, '0')}`;

	const stateLabel = (d: DownloadView) => t(`download.${d.state}` as Key);
	const tones: Record<DownloadView['state'], Tone> = {
		metadata: 'transit',
		queued: 'dock',
		downloading: 'transit',
		processing: 'transit',
		paused: 'dock',
		seeding: 'ok',
		done: 'ok',
		error: 'ko'
	};
	const queued = (d: DownloadView) => ['queued', 'downloading', 'paused'].includes(d.state);
	const progress = (d: DownloadView) => percent(d.received, d.size);
	const now = (d: DownloadView) =>
		d.state === 'downloading' && d.size > 0 ? pct(progress(d)) : stateLabel(d);
	function rate(d: DownloadView): string {
		if (d.speed > 0) return speed(d.speed);
		if (d.upSpeed > 0) return `↑ ${speed(d.upSpeed)}`;
		return '';
	}

	// The label of a download Fret does not carry: what it would be as a parcel.
	const asFile = $derived(
		selected
			? ({
					id: 0,
					number: 'FR-····',
					name: selected.name,
					url: '',
					subdir: '',
					size: selected.size,
					received: selected.received,
					hoster: data?.client.driver ?? '',
					createdAt: selected.addedAt,
					updatedAt: selected.addedAt
				} as unknown as FileView)
			: undefined
	);

	async function act(fn: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await fn();
			await load();
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			busy = false;
		}
	}
	const path = (d: DownloadView) => `/clients/${id}/downloads/${encodeURIComponent(d.id)}`;
	const pause = (d: DownloadView) => act(() => api.post(`${path(d)}/pause`));
	const resume = (d: DownloadView) => act(() => api.post(`${path(d)}/resume`));
	const take = (d: DownloadView) =>
		act(async () => {
			await api.post<PackageView>(`${path(d)}/take`);
			await goto(resolve('/(app)'));
		});
	function remove(d: DownloadView) {
		if (!confirm(t('client.removeDownloadConfirm', { download: d.name, name }))) return;
		void act(() => api.delete(path(d)));
	}
	function removeFiles(d: DownloadView) {
		const weight = bytes(d.size);
		if (!confirm(t('client.deleteConfirm', { download: d.name, name, weight }))) return;
		void act(() => api.delete(`${path(d)}?files=true`));
	}

	const total = $derived({
		down: downloads.reduce((n, d) => n + d.speed, 0),
		up: downloads.reduce((n, d) => n + d.upSpeed, 0)
	});
	const leadParts = $derived.by(() => {
		const out: Part[] = [];
		if (total.down)
			out.push(...tParts('client.lead.down', { speed: speed(total.down) }, ['speed']));
		if (out.length) out.push({ text: ' ', fig: false });
		if (total.up) out.push(...tParts('client.lead.up', { speed: speed(total.up) }, ['speed']));
		return out;
	});
	const kicker = $derived(
		data
			? [
					t(`client.kind.${data.client.kind}` as Key),
					data.client.version,
					outside.length ? t('client.outside', { n: outside.length }) : ''
				]
					.filter(Boolean)
					.join(' · ')
			: ''
	);

	useScene(() => (selected ? stage : null));
</script>

<svelte:head><title>{name || t('client.title')} · Fret</title></svelte:head>

{#snippet stage()}
	{#if selected && asFile}
		<ParcelScene
			file={parcel ?? asFile}
			pkg={parcelPkg}
			stamps={parcel
				? stampsOf(parcel, null)
				: [
						{
							label: selected.fileId ? t('stamp.stored') : stateLabel(selected),
							sub: selected.fileId ? number(selected) : t('client.outsideStamp'),
							tone: tones[selected.state]
						}
					]}
			caption={stateLabel(selected)}
			title={selected.name}
		>
			<dl class="sheet">
				<div>
					<dt>{t('parcel.received')}</dt>
					<dd>
						{selected.size > 0
							? `${bytes(selected.received)} / ${bytes(selected.size)}`
							: bytes(selected.received)}
					</dd>
				</div>
				{#if data?.client.kind === 'torrent'}
					<div>
						<dt>{t('client.sent')}</dt>
						<dd>{bytes(selected.uploaded)}</dd>
					</div>
					<div>
						<dt>{t('client.ratio')}</dt>
						<dd>
							{selected.ratio.toLocaleString(i18n.locale, {
								minimumFractionDigits: 2,
								maximumFractionDigits: 2
							})}
						</dd>
					</div>
				{/if}
				{#if Date.parse(selected.addedAt) > 0}
					<div>
						<dt>{t('client.added')}</dt>
						<dd>{day(selected.addedAt)}</dd>
					</div>
				{/if}
			</dl>
			{#if selected.path}
				<div class="landing">
					{t('client.place', { name })}
					<span class="mono">{selected.path}</span>
				</div>
			{/if}
			{#if selected.error}<p class="err">{selected.error}</p>{/if}

			<div class="actions">
				{#if parcel}
					<a
						class="btn btn-sm btn-primary"
						href={resolve('/(app)/parcels/[id]', { id: number(selected) })}
						>{t('dock.openParcel')}</a
					>
				{:else if !selected.fileId}
					<button
						class="btn btn-sm btn-primary"
						type="button"
						disabled={busy}
						onclick={() => take(selected)}>{t('client.take')}</button
					>
				{/if}
				{#if !parcel && !opened && (data?.client.kind === 'torrent' || queued(selected))}
					<a class="btn btn-sm" href="{here}?d={encodeURIComponent(selected.id)}"
						>{t('details.open')}</a
					>
				{/if}
				{#if selected.state === 'paused' || selected.state === 'error'}
					<button class="btn btn-sm" type="button" disabled={busy} onclick={() => resume(selected)}
						>{t('client.resume')}</button
					>
				{:else if selected.state !== 'done' && !(data?.client.kind === 'usenet' && selected.state === 'processing')}
					<button class="btn btn-sm" type="button" disabled={busy} onclick={() => pause(selected)}
						>{t('client.pause')}</button
					>
				{/if}
				{#if !parcel || parcel.status === 'finished'}
					<button class="btn btn-sm" type="button" disabled={busy} onclick={() => remove(selected)}
						>{t('client.remove', { name })}</button
					>
					<button
						class="btn btn-sm btn-danger"
						type="button"
						disabled={busy}
						onclick={() => removeFiles(selected)}>{t('warehouse.deleteFiles')}</button
					>
				{/if}
			</div>
			{#if !selected.fileId}<p class="help">{t('client.takeHint')}</p>{/if}
		</ParcelScene>
	{/if}
{/snippet}

{#if opened}
	<a class="crumb" href={here}>← {name}</a>
{:else}
	<a class="crumb" href={resolve('/(app)/carriers')}>← {t('nav.carriers')}</a>
{/if}

{#if data && opened}
	<ScreenTitle kicker={name} title={opened.name || NONE} subtitle={stateLabel(opened)} />
	{#if error}<p class="alert" role="alert">{error}</p>{/if}
	<DownloadDetails client={data.client} download={opened.id} locked={opened.fileId > 0} />
{:else if notFound}
	<section class="empty">
		<h1 class="display">{t('error.not_found')}</h1>
		<a class="btn" href={resolve('/(app)/carriers')}>{t('nav.carriers')}</a>
	</section>
{:else if data && !data.readAt}
	<ScreenTitle {kicker} title={t('client.reading', { name })} subtitle={data.client.error} />
{:else if data && !downloads.length}
	<section class="empty">
		<h1 class="display">{t('client.empty', { name })}.</h1>
		<p>{t('client.emptyHint')}</p>
		<a class="btn btn-primary" href={resolve('/(app)/shipments/new')}
			>{t('shipment.new')}<kbd>N</kbd></a
		>
	</section>
{:else if data}
	<ScreenTitle
		{kicker}
		title={t('client.titleHead', { n: downloads.length })}
		muted={t('client.titleTail', { name })}
	>
		{#snippet lead()}
			{#each leadParts as part, i (i)}{#if part.fig}<span class="fig">{part.text}</span
					>{:else}{part.text}{/if}{/each}
		{/snippet}
	</ScreenTitle>

	{#if data.client.status !== 'ok'}<p class="alert">{t('client.away', { name })}</p>{/if}
	{#if error}<p class="alert" role="alert">{error}</p>{/if}

	<div class="filters">
		<label class="sr-only" for="cl-q">{t('client.search')}</label>
		<input
			id="cl-q"
			class="input"
			type="search"
			placeholder={t('client.search')}
			bind:value={text}
		/>
		<div class="words" role="radiogroup" aria-label={t('client.title')}>
			{#each ['all', 'outside'] as const as f (f)}
				<button
					class="tab"
					type="button"
					role="radio"
					aria-checked={only === f}
					onclick={() => (only = f)}>{t(`client.filter.${f}`)}</button
				>
			{/each}
		</div>
	</div>

	{#each groups as g (g.id)}
		<section aria-labelledby="g-{g.id}">
			<h2 class="caps head" id="g-{g.id}">
				<span>{t(`client.group.${g.id}`)}</span><span class="mono">{g.list.length}</span>
			</h2>
			{#each g.list.slice(0, MAX_PER_GROUP) as d (d.id)}
				<button
					class="row"
					class:selected={d.id === selected?.id}
					type="button"
					aria-pressed={d.id === selected?.id}
					onclick={() => (picked = d.id)}
				>
					<span class="main">
						<span class="name">{d.name || NONE}</span>
						<span class="mono sub"
							>{[d.fileId ? number(d) : t('client.outsideStamp'), d.size > 0 ? bytes(d.size) : '']
								.filter(Boolean)
								.join(' · ')}</span
						>
					</span>
					<span class="state">
						{#if d.state === 'error'}
							<span class="ko"><ToneIcon tone="ko" />{now(d)}</span>
						{:else}
							<span class="mono now">{now(d)}</span>
						{/if}
						{#if rate(d)}<span class="mono info">{rate(d)}</span>{/if}
					</span>
					{#if g.id === 'active' && d.size > 0}
						<span
							class="hair"
							role="progressbar"
							aria-valuenow={Math.round(progress(d))}
							aria-valuemin={0}
							aria-valuemax={100}><i style:width="{progress(d)}%"></i></span
						>
					{/if}
				</button>
			{/each}
			{#if g.list.length > MAX_PER_GROUP}
				<p class="more">{t('dock.more', { n: g.list.length - MAX_PER_GROUP })}</p>
			{/if}
		</section>
	{:else}
		<p class="none">{t('client.noMatch')}.</p>
	{/each}
{/if}

<style>
	.crumb {
		font-size: 13px;
		color: var(--text-3);
		text-decoration: none;
		margin: -24px 0 -16px;
	}
	.crumb:hover {
		color: var(--text-2);
	}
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
		margin: 0 0 8px;
		color: var(--text-2);
		font-size: 17px;
	}
	.fig {
		font-family: var(--font-mono);
		color: var(--text);
	}
	.filters {
		display: flex;
		gap: 10px;
		flex-wrap: wrap;
		align-items: center;
	}
	.filters input {
		flex: 1 1 260px;
	}
	.words {
		display: flex;
		gap: 18px;
		padding: 0 6px;
	}
	.tab {
		border: 0;
		background: none;
		padding: 0;
		font: 600 15px var(--font-body);
		letter-spacing: -0.01em;
		color: var(--text-3);
		cursor: pointer;
	}
	.tab:hover {
		color: var(--text-2);
	}
	.tab[aria-checked='true'] {
		color: var(--text);
	}
	.head {
		margin: 0 0 6px;
		display: flex;
		justify-content: space-between;
		padding: 0 14px 6px;
	}
	.head .mono {
		font-size: 11px;
		letter-spacing: 0;
	}
	.row {
		position: relative;
		width: 100%;
		display: flex;
		align-items: center;
		gap: 16px;
		text-align: left;
		border: 0;
		border-radius: var(--r-key);
		padding: 10px 14px;
		background: transparent;
		font: inherit;
		color: inherit;
		cursor: pointer;
	}
	.row:hover {
		background: color-mix(in srgb, var(--surface-2) 60%, transparent);
	}
	.row.selected {
		background: var(--surface-2);
		box-shadow: inset 0 1px 0 var(--line);
	}
	.main {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.name {
		font-size: 15px;
		font-weight: 600;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.sub {
		font-size: 12px;
		color: var(--text-3);
	}
	.state {
		flex: none;
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 2px;
	}
	.info {
		font-size: 12px;
		color: var(--text-3);
	}
	.ko {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 13px;
		font-weight: 600;
		color: var(--err);
	}
	.hair {
		position: absolute;
		left: 14px;
		right: 14px;
		bottom: 4px;
		height: 2px;
		border-radius: 2px;
		background: var(--track);
	}
	.hair i {
		display: block;
		height: 2px;
		border-radius: 2px;
		background: var(--accent);
	}
	.more,
	.none {
		margin: 0;
		padding: 8px 14px;
		font-size: 14px;
		color: var(--text-2);
	}
	/* Scene details */
	.sheet {
		margin-top: 20px;
	}
	.landing {
		margin-top: 18px;
	}
	.actions {
		margin-top: 22px;
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		justify-content: center;
	}
	.err {
		margin: 16px 0 0;
		width: 100%;
		font-size: 13px;
		color: var(--err);
		overflow-wrap: anywhere;
	}
	.help {
		margin: 14px 0 0;
		width: 100%;
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
		text-align: center;
	}
</style>
