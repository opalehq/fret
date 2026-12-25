<script lang="ts">
	import { shipmentName } from '#lib/shipments.ts';
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import {
		api,
		ApiError,
		type FileView,
		type PackageView,
		type Stock,
		type WarehousePage
	} from '#lib/api.ts';
	import { bytes, clock, day, NONE } from '#lib/format.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { live } from '#lib/live.svelte.ts';
	import { queue } from '#lib/queue.svelte.ts';
	import { useScene } from '#lib/scene.svelte.ts';
	import { statusLabel } from '#lib/statuses.ts';
	import { t, tParts, type Key, type Part } from '#lib/i18n/index.svelte.ts';
	import { carrierList, carrierTitle } from '#lib/carriers.svelte.ts';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';
	import ParcelScene from '#lib/components/ParcelScene.svelte';
	import WarehouseViews from '#lib/components/WarehouseViews.svelte';
	import type { StampMark } from '#lib/components/ShippingLabel.svelte';

	// The warehouse: stock (disk, stored, this week, heaviest folders) and the register of the
	// shipments stored away from the dock, with search. The selected shipment is shown in the scene.

	const PAGE = 20;
	const message = (err: unknown) =>
		err instanceof ApiError ? errorMessage(err) : t('error.generic');

	// ---------- Stock ----------
	let stock = $state<Stock | null>(null);
	async function loadStock() {
		try {
			stock = await api.get<Stock>('/warehouse/stock');
		} catch {
			stock = null; // the register still works without the stock
		}
	}
	const used = $derived(stock?.disk ? stock.disk.total - stock.disk.free : 0);
	const usedPct = $derived(stock?.disk?.total ? (used / stock.disk.total) * 100 : 0);
	const dirLabel = (dir: string) => (dir ? `${dir}/` : t('warehouse.root'));
	// A long path keeps its end, where the folder names are.
	const tail = (path: string, max = 42) =>
		path.length > max ? `…${path.slice(-(max - 1))}` : path;

	// ---------- Register ----------
	type Period = '7d' | '30d' | 'all';
	const periods: Period[] = ['7d', '30d', 'all'];
	let text = $state(page.url.searchParams.get('q') ?? '');
	let carrier = $state('');
	let period = $state<Period>('all');
	let items = $state<PackageView[]>([]);
	let total = $state(0);
	let loading = $state(false);
	let loaded = $state(false);
	let error = $state('');
	let seq = 0;

	const filtered = $derived(text.trim() !== '' || carrier !== '' || period !== 'all');

	async function load(append = false) {
		const mine = ++seq;
		loading = true;
		error = '';
		const params = new URLSearchParams({
			q: text.trim(),
			carrier,
			period,
			offset: String(append ? items.length : 0),
			limit: String(append ? PAGE : Math.max(PAGE, items.length))
		});
		try {
			const res = await api.get<WarehousePage>(`/warehouse?${params}`);
			if (mine !== seq) return; // a newer search answered first
			items = append ? [...items, ...res.packages] : res.packages;
			total = res.total;
		} catch (err) {
			if (mine === seq) error = message(err);
		} finally {
			if (mine === seq) {
				loading = false;
				loaded = true;
			}
		}
	}

	// Searching waits for a pause in typing; filters apply at once. A ?q= in the address (link from a
	// parcel) starts the search.
	let timer: ReturnType<typeof setTimeout> | undefined;
	function onSearch() {
		clearTimeout(timer);
		timer = setTimeout(() => {
			items = [];
			load();
		}, 300);
	}
	function setFilter(fn: () => void) {
		fn();
		items = [];
		load();
	}

	onMount(() => {
		load();
		loadStock();
		// A shipment stored meanwhile (automatically or from the dock) appears at the top.
		const stops = [
			live.on('package.stored', () => {
				load();
				loadStock();
			}),
			live.on('warehouse.cleaned', () => {
				load();
				loadStock();
			}),
			live.on('hello', () => load())
		];
		return () => stops.forEach((s) => s());
	});

	// ---------- A shipment ----------
	let picked = $state<number | null>(null);
	const selected = $derived(items.find((p) => p.id === picked) ?? items[0]);
	let busy = $state<Record<number, boolean>>({});
	let rowError = $state<Record<number, string>>({});
	let passwords = $state<Record<number, string>>({});

	const weight = (p: PackageView) =>
		p.files.reduce((n, f) => (f.status === 'finished' && f.size > 0 ? n + f.size : n), 0);
	const carriers = (p: PackageView) =>
		[...new Set(p.files.map((f) => carrierTitle(f.hoster)).filter(Boolean))].join(', ');
	const place = (p: PackageView) => t('shipment.warehousePrefix') + (p.dir ? `${p.dir}/` : '');

	// Parcels grouped by folder of the consignment tree, the shipment root first.
	function tree(p: PackageView): [string, FileView[]][] {
		const groups: Record<string, FileView[]> = {};
		for (const f of p.files) (groups[f.subdir] ??= []).push(f);
		return Object.entries(groups).sort(([a], [b]) => a.localeCompare(b));
	}

	// The stub of a stored shipment: registered, delivered, stored.
	function stampsOf(p: PackageView): StampMark[] {
		const last = p.files
			.map((f) => f.updatedAt)
			.sort()
			.at(-1);
		const out: StampMark[] = [
			{ label: t('stamp.registered'), sub: clock(p.createdAt), tone: 'dock' }
		];
		if (last) out.push({ label: t('stamp.finished'), sub: clock(last), tone: 'ok' });
		out.push({ label: t('stamp.stored'), sub: p.storedAt ? day(p.storedAt) : NONE, tone: 'dock' });
		return out;
	}

	const archiveRe = /\.(zip|rar|7z)$|\.7z\.\d{3}$|\.r\d{2}$|\.part0*1\.rar$/i;
	const unpackFailed = (p: PackageView) => p.files.some((f) => f.unpackError);
	const canUnpack = (p: PackageView) =>
		p.files.some(
			(f) =>
				f.status === 'finished' &&
				(f.unpackError || (!f.unpacked && (f.clientId ? f.archives > 0 : archiveRe.test(f.name))))
		);

	async function act(p: PackageView, fn: () => Promise<unknown>, after: 'reload' | 'drop') {
		busy[p.id] = true;
		rowError[p.id] = '';
		try {
			await fn();
			if (after === 'drop') {
				items = items.filter((x) => x.id !== p.id);
				total = Math.max(0, total - 1);
				loadStock();
			} else {
				await load();
			}
		} catch (err) {
			rowError[p.id] = message(err);
		} finally {
			busy[p.id] = false;
		}
	}

	function unpackAgain(p: PackageView, e: SubmitEvent) {
		e.preventDefault();
		const pw = passwords[p.id]?.trim();
		act(p, () => api.post(`/packages/${p.id}/unpack`, pw ? { password: pw } : undefined), 'reload');
	}
	function removeFromRegister(p: PackageView) {
		if (!confirm(t('warehouse.removeConfirm', { name: shipmentName(p) }))) return;
		act(p, () => api.delete(`/packages/${p.id}`), 'drop');
	}
	function deleteFiles(p: PackageView) {
		if (!confirm(t('warehouse.deleteConfirm', { name: shipmentName(p), weight: bytes(weight(p)) })))
			return;
		void act(p, () => deleteWithFiles(p), 'drop');
	}
	// A client that downloads straight into the warehouse has no other copy: ask again, for both.
	async function deleteWithFiles(p: PackageView) {
		try {
			await api.delete(`/packages/${p.id}?files=true`);
		} catch (err) {
			if (!(err instanceof ApiError) || err.code !== 'shared_with_client') throw err;
			if (!confirm(t('warehouse.deleteShared', { name: shipmentName(p) }))) throw err;
			await api.delete(`/packages/${p.id}?files=true&client=files`);
		}
	}

	const storeAfter = $derived(queue.state?.settings.storeAfter);

	const count = $derived(stock ? (stock.stored.shipments ?? 0) : total);
	const kicker = $derived(
		[
			storeAfter ? t('warehouse.kicker.auto', { n: storeAfter }) : t('warehouse.kicker.manual'),
			stock ? t('warehouse.kicker.week', { n: stock.week.parcels }) : ''
		]
			.filter(Boolean)
			.join(' · ')
	);
	const leadParts = $derived.by(() => {
		if (!stock) return [{ text: t('warehouse.subtitle'), fig: false }] as Part[];
		const out = tParts(
			'warehouse.lead.stored',
			{ bytes: bytes(stock.stored.bytes), n: stock.stored.parcels },
			['bytes']
		);
		if (stock.disk) {
			out.push({ text: ' ', fig: false });
			out.push(...tParts('warehouse.lead.free', { free: bytes(stock.disk.free) }, ['free']));
		}
		return out;
	});

	useScene(() => (selected ? stage : null));
</script>

<svelte:head><title>{t('nav.warehouse')} · Fret</title></svelte:head>

{#snippet stage()}
	{#if selected && selected.files[0]}
		{@const p = selected}
		<ParcelScene
			file={p.files[0]}
			pkg={p}
			stamps={stampsOf(p)}
			caption="{t('nav.warehouse')} · {dirLabel(p.dir)}"
			title={shipmentName(p)}
		>
			<p class="from">
				{t('dock.parcels', { n: p.files.length })}, {t('warehouse.storedOn', {
					date: p.storedAt ? day(p.storedAt) : NONE
				})}
			</p>
			<dl class="sheet">
				<div>
					<dt>{t('label.totalWeight')}</dt>
					<dd>{bytes(weight(p))}</dd>
				</div>
				<div>
					<dt>{t('label.carrier')}</dt>
					<dd>{carriers(p) || NONE}</dd>
				</div>
				<div>
					<dt>{t('label.priority')}</dt>
					<dd>{t(`priority.${p.priority}` as Key)}</dd>
				</div>
			</dl>
			<div class="landing">
				{t('warehouse.place')}
				<span class="mono">{place(p)}</span>
			</div>

			<div class="parcels">
				<div class="caps">{t('warehouse.parcelsIn')}</div>
				{#each tree(p) as [dir, files] (dir)}
					{#if dir}<div class="dir mono">{dir}/</div>{/if}
					<ul class:nested={!!dir}>
						{#each files as f (f.id)}
							<li>
								<a class="mono" href={resolve('/(app)/parcels/[id]', { id: f.number })}
									>{f.number}</a
								>
								<span class="fn" title={statusLabel(f.status)}>{f.name || f.url}</span>
								<span class="mono">{f.size >= 0 ? bytes(f.size) : NONE}</span>
							</li>
						{/each}
					</ul>
				{/each}
			</div>

			{#if canUnpack(p)}
				<form class="unpack" onsubmit={(e) => unpackAgain(p, e)}>
					{#if unpackFailed(p)}
						<span class="ko">{p.files.find((f) => f.unpackError)?.unpackError}</span>
						<label class="sr-only" for="pw-{p.id}">{t('common.password')}</label>
						<input
							id="pw-{p.id}"
							class="input"
							type="password"
							autocomplete="off"
							placeholder={t('warehouse.passwordOptional')}
							bind:value={passwords[p.id]}
						/>
					{:else}
						<span>{t('warehouse.notUnpacked')}</span>
					{/if}
					<button class="btn btn-sm" type="submit" disabled={busy[p.id]}
						>{t('warehouse.unpackAgain')}</button
					>
				</form>
			{/if}
			{#if rowError[p.id]}<p class="alert" role="alert">{rowError[p.id]}</p>{/if}

			<div class="scene-actions">
				<button
					class="btn btn-sm"
					type="button"
					disabled={busy[p.id]}
					onclick={() => removeFromRegister(p)}>{t('warehouse.remove')}</button
				>
				<button
					class="btn btn-sm btn-danger"
					type="button"
					disabled={busy[p.id]}
					onclick={() => deleteFiles(p)}
				>
					<svg
						width="14"
						height="14"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						stroke-width="1.6"
						stroke-linecap="round"
						stroke-linejoin="round"
						aria-hidden="true"><path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3" /></svg
					>
					{t('warehouse.deleteFiles')}
				</button>
			</div>

			{#if stock?.disk}
				<p class="caps scene-label">{t('warehouse.yourDisk')}</p>
				<div class="disk">
					<div class="disk-line">
						<span class="disk-path" title={stock.root}>{tail(stock.root, 28)}</span>
						<span class="mono">
							{t('warehouse.usedOf', { used: bytes(used), total: bytes(stock.disk.total) })}
						</span>
					</div>
					<div
						class="meter"
						role="meter"
						aria-label={t('warehouse.used')}
						aria-valuenow={Math.round(usedPct)}
						aria-valuemin={0}
						aria-valuemax={100}
					>
						<i style:width="{usedPct}%"></i>
					</div>
				</div>
			{/if}
			{#if stock?.dirs.length}
				<p class="caps scene-label">{t('warehouse.folders')}</p>
				<dl class="sheet">
					{#each stock.dirs as d (d.dir)}
						<div>
							<dt class="mono">{dirLabel(d.dir)}</dt>
							<dd>{bytes(d.bytes)}</dd>
						</div>
					{/each}
				</dl>
			{/if}
		</ParcelScene>
	{/if}
{/snippet}

<WarehouseViews />

{#if loaded && !loading && !filtered && items.length === 0}
	<section class="empty">
		<h1 class="display">{t('warehouse.empty')}.</h1>
		<p>
			{storeAfter ? t('warehouse.emptyHint', { n: storeAfter }) : t('warehouse.emptyHintManual')}
		</p>
		<a class="btn" href={resolve('/(app)')}>{t('nav.dock')}</a>
	</section>
{:else}
	<ScreenTitle
		{kicker}
		title={t('warehouse.titleHead', { n: count })}
		muted={t('warehouse.titleTail', { n: count })}
	>
		{#snippet lead()}
			{#each leadParts as part, i (i)}{#if part.fig}<span class="fig">{part.text}</span
					>{:else}{part.text}{/if}{/each}
		{/snippet}
	</ScreenTitle>

	<section class="register" aria-labelledby="reg-title">
		<h2 class="caps head" id="reg-title">
			<span>{t('warehouse.register')}</span>
			<span class="mono">{loaded ? total : ''}</span>
		</h2>

		<div class="filters">
			<label class="sr-only" for="wh-q">{t('warehouse.search')}</label>
			<input
				id="wh-q"
				class="input"
				type="search"
				placeholder={t('warehouse.searchPlaceholder')}
				bind:value={text}
				oninput={onSearch}
			/>
			<label class="sr-only" for="wh-carrier">{t('label.carrier')}</label>
			<select
				id="wh-carrier"
				class="input"
				value={carrier}
				onchange={(e) => setFilter(() => (carrier = e.currentTarget.value))}
			>
				<option value="">{t('warehouse.allCarriers')}</option>
				{#each carrierList() as c (c.name)}
					<option value={c.name}>{c.title}</option>
				{/each}
			</select>
			<div class="periods" role="radiogroup" aria-label={t('warehouse.period')}>
				{#each periods as p (p)}
					<button
						class="tab"
						type="button"
						role="radio"
						aria-checked={period === p}
						onclick={() => setFilter(() => (period = p))}
						>{t(`warehouse.period.${p}` as Key)}</button
					>
				{/each}
			</div>
		</div>

		{#if error}<p class="alert" role="alert">{error}</p>{/if}

		<div class="rows">
			{#each items as p (p.id)}
				<button
					class="row"
					class:selected={p.id === selected?.id}
					type="button"
					aria-pressed={p.id === selected?.id}
					onclick={() => (picked = p.id)}
				>
					<span class="tag" aria-hidden="true"><i></i><i class="bars"></i></span>
					<span class="main">
						<span class="name">{shipmentName(p)}</span>
						<span class="mono sub"
							>{place(p)} · {t('warehouse.storedOn', {
								date: p.storedAt ? day(p.storedAt) : NONE
							})}</span
						>
					</span>
					<span class="right">
						<span class="mono">{bytes(weight(p))}</span>
						<span class="mono info"
							>{t('dock.parcels', { n: p.files.length })}{carriers(p)
								? ` · ${carriers(p)}`
								: ''}</span
						>
					</span>
				</button>
			{:else}
				{#if loaded && !loading}
					<div class="none">
						<b>{t('warehouse.noMatch')}.</b>
						<span>{t('warehouse.noMatchHint')}</span>
					</div>
				{/if}
			{/each}
		</div>

		{#if items.length < total}
			<div class="more">
				<button class="btn" type="button" disabled={loading} onclick={() => load(true)}
					>{t('warehouse.more', { n: total - items.length })}</button
				>
			</div>
		{/if}
	</section>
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
	.filters {
		display: flex;
		gap: 10px;
		flex-wrap: wrap;
		align-items: center;
		padding: 0 0 12px;
	}
	.filters input {
		flex: 1 1 260px;
	}
	.filters select {
		flex: 0 1 220px;
	}
	.periods {
		display: flex;
		gap: 6px;
	}
	.periods {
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
	.rows {
		display: flex;
		flex-direction: column;
	}
	.row {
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
	.tag {
		width: 30px;
		height: 40px;
		flex: none;
		border-radius: 4px;
		background: var(--label);
		box-shadow:
			inset 0 0 0 1px var(--label-edge),
			0 4px 10px rgb(0 0 0 / 0.25);
		display: flex;
		flex-direction: column;
		justify-content: flex-end;
		gap: 3px;
		padding: 5px;
	}
	.tag i {
		display: block;
		height: 1.5px;
		background: var(--label-ink);
	}
	.tag .bars {
		height: 10px;
		background: repeating-linear-gradient(
			90deg,
			var(--label-ink) 0 1.5px,
			transparent 1.5px 3px,
			var(--label-ink) 3px 4px,
			transparent 4px 6px
		);
	}
	.main {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 3px;
	}
	.name {
		font-size: 17px;
		line-height: 22px;
		font-weight: 600;
		letter-spacing: -0.02em;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.sub,
	.info {
		font-size: 12px;
		line-height: 16px;
		color: var(--text-3);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.right {
		flex: none;
		max-width: 260px;
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 2px;
	}
	.none {
		padding: 24px 14px;
		display: flex;
		flex-direction: column;
		gap: 4px;
		color: var(--text-2);
		font-size: 14px;
	}
	.none b {
		color: var(--text);
		font-weight: 600;
	}
	.more {
		display: flex;
		justify-content: center;
		padding-top: 16px;
	}

	/* Scene: the selected shipment */
	.from {
		margin: 4px 0 20px;
		font-size: 15px;
		color: var(--text-2);
		text-align: center;
	}
	.landing {
		margin-top: 18px;
	}
	.parcels {
		width: 100%;
		margin-top: 18px;
		padding-top: 14px;
		border-top: 1px solid var(--line);
	}
	.parcels ul {
		list-style: none;
		margin: 8px 0 0;
		padding: 0;
	}
	.parcels ul.nested {
		padding-left: 14px;
	}
	.parcels li {
		display: grid;
		grid-template-columns: 64px minmax(0, 1fr) auto;
		gap: 10px;
		padding: 4px 0;
		font-size: 13px;
	}
	.parcels li a {
		color: var(--text-2);
		font-size: 12px;
	}
	.parcels .fn {
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.parcels li .mono:last-child {
		font-size: 12px;
		color: var(--text-3);
	}
	.parcels .dir {
		margin-top: 8px;
		font-size: 12px;
		color: var(--text-3);
	}
	.unpack {
		width: 100%;
		margin-top: 16px;
		display: flex;
		gap: 8px;
		flex-wrap: wrap;
		align-items: center;
		font-size: 13px;
		color: var(--text-2);
	}
	.unpack .ko {
		color: var(--err);
	}
	.unpack .input {
		flex: 1 1 160px;
	}
	.scene-label {
		align-self: stretch;
		margin: 30px 0 12px;
	}
	.disk {
		width: 100%;
	}
	.disk-line {
		display: flex;
		justify-content: space-between;
		gap: 12px;
		font-size: 14px;
		color: var(--text-2);
	}
	.disk-path {
		min-width: 0;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.disk-line .mono {
		flex: none;
		color: var(--text);
	}
	.meter {
		margin-top: 9px;
		height: 4px;
		border-radius: 3px;
		background: var(--line-2);
		overflow: hidden;
	}
	.meter i {
		display: block;
		height: 100%;
		border-radius: 3px;
		background: var(--text);
	}
	.sheet dt.mono {
		font-size: 13px;
	}
	.scene-actions {
		margin-top: 20px;
		display: flex;
		gap: 10px;
		flex-wrap: wrap;
		justify-content: center;
	}
</style>
