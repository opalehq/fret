<script lang="ts">
	import { resolve } from '$app/paths';
	import { api, ApiError, storable, type QueueSettings } from '#lib/api.ts';
	import { arrival, bytes, NONE, speed } from '#lib/format.ts';
	import { queue } from '#lib/queue.svelte.ts';
	import { useScene } from '#lib/scene.svelte.ts';
	import {
		atDoor,
		entrusted,
		priorityLabel,
		stageIds,
		stageLabel,
		stageOf,
		type Stage
	} from '#lib/statuses.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { t, tParts, type Key, type Part } from '#lib/i18n/index.svelte.ts';
	import { carrierTitle } from '#lib/carriers.svelte.ts';
	import Door from '#lib/components/Door.svelte';
	import ParcelCard from '#lib/components/ParcelCard.svelte';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';
	import ParcelScene from '#lib/components/ParcelScene.svelte';
	import { stampsOf } from '#lib/stamps.ts';
	import { shipmentDir, shipmentName } from '#lib/shipments.ts';
	import type { FileView } from '#lib/api.ts';

	const MAX_PER_STAGE = 30;

	const settings = $derived(queue.state?.settings);
	const effective = $derived(queue.state?.effective);
	const active = $derived(queue.files.filter(atDoor).sort((a, b) => a.id - b.id));
	const doors = $derived(
		Array.from({ length: Math.max(settings?.slots ?? 0, active.length) }, (_, i) => active[i])
	);
	const doorOf = (f: FileView) => {
		const i = active.findIndex((a) => a.id === f.id);
		return i >= 0 ? i + 1 : null;
	};

	// The lists under the doors: every stage, without the parcels already shown in a door.
	const byStage = $derived.by(() => {
		const out: Record<Stage, FileView[]> = {
			dock: [],
			transit: [],
			delivered: [],
			unpacked: [],
			returns: []
		};
		for (const f of queue.files) if (!atDoor(f)) out[stageOf(f)].push(f);
		// Latest delivered, unpacked and returned first.
		for (const s of ['delivered', 'unpacked', 'returns'] as const)
			out[s].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
		return out;
	});
	const stages = $derived(stageIds.filter((s) => byStage[s].length > 0));

	// Selected parcel, shown in the scene: the one picked, else the first door, else the first parcel.
	let picked = $state<number | null>(null);
	const selected = $derived(
		queue.files.find((f) => f.id === picked) ??
			active[0] ??
			stages.map((s) => byStage[s][0]).find(Boolean)
	);
	const selectedPkg = $derived(
		selected ? queue.packages.find((p) => p.id === selected.packageId) : undefined
	);
	const selectedDoor = $derived(selected ? doorOf(selected) : null);

	const inTransit = $derived(queue.files.filter((f) => stageOf(f) === 'transit').length);
	// Title: what most matters on the dock right now, in that order.
	const headline = $derived.by(() => {
		const count = (st: Stage[]) => queue.files.filter((f) => st.includes(stageOf(f))).length;
		const rows: [number, Key][] = [
			[inTransit, 'dock.titleTail.transit'],
			[count(['dock']), 'dock.titleTail.dock'],
			[count(['delivered', 'unpacked']), 'dock.titleTail.delivered'],
			[count(['returns']), 'dock.titleTail.returns']
		];
		const [n, key] = rows.find(([n]) => n > 0) ?? [0, 'dock.titleTail.dock'];
		return { n, tail: t(key, { n }) };
	});
	const left = (f: FileView) => (f.size > 0 ? Math.max(0, f.size - f.received) : 0);
	// Seconds until the last parcel in transit arrives. The doors share their speed; each entrusted
	// parcel has its own, and one that does not move leaves the time unknown.
	const secondsLeft = $derived.by(() => {
		const speedAtDoors = active.reduce((n, f) => n + f.speed, 0);
		const leftAtDoors = active.reduce((n, f) => n + left(f), 0);
		const times = leftAtDoors > 0 ? [leftAtDoors / speedAtDoors] : [];
		for (const f of queue.files)
			if (entrusted(f) && f.status === 'downloading' && (f.size <= 0 || left(f) > 0))
				times.push(f.size > 0 ? left(f) / f.speed : Infinity);
		return Math.max(0, ...times);
	});
	const eta = $derived(Number.isFinite(secondsLeft) ? arrival(secondsLeft, 1) : NONE);
	const freeDoors = $derived(settings ? Math.max(0, settings.slots - active.length) : 0);
	const leadParts = $derived.by(() => {
		const out: Part[] = [];
		const add = (parts: Part[]) => {
			if (out.length) out.push({ text: ' ', fig: false });
			out.push(...parts);
		};
		const total = queue.state?.speed ?? 0;
		if (total > 0) add(tParts('dock.lead.speed', { speed: speed(total) }, ['speed']));
		if (settings && active.length > 0)
			add([
				{
					text:
						freeDoors > 0
							? t('dock.lead.free', { n: freeDoors, total: settings.slots })
							: t('dock.lead.busy'),
					fig: false
				}
			]);
		if (eta !== NONE) add(tParts('dock.lead.eta', { time: eta }, ['time']));
		return out;
	});

	// Packages received by collection, awaiting confirmation.
	const held = $derived(queue.packages.filter((p) => p.held));

	// Delivered shipments ready to leave the dock for the warehouse.
	const storableCount = $derived(queue.packages.filter(storable).length);
	let storing = $state(false);
	async function storeAll() {
		storing = true;
		try {
			await api.post('/warehouse/store');
			error = '';
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			storing = false;
		}
	}
	let confirming = $state(0);
	async function confirmPackage(id: number) {
		confirming = id;
		error = '';
		try {
			await api.post(`/packages/${id}/confirm`);
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			confirming = 0;
		}
	}
	async function refusePackage(id: number, name: string) {
		if (!confirm(t('collect.refuseConfirm', { name }))) return;
		try {
			await api.delete(`/packages/${id}`);
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		}
	}

	let toggling = $state(false);
	let error = $state('');
	async function toggleOpen() {
		if (!settings) return;
		toggling = true;
		error = '';
		try {
			await api.put<QueueSettings>('/settings/queue', { ...settings, open: !settings.open });
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			toggling = false;
		}
	}

	const gauge = $derived(
		effective
			? t('band.gauge', {
					value: effective.speedLimit > 0 ? speed(effective.speedLimit) : t('band.unlimited')
				})
			: ''
	);

	// The line above the title: is the dock open, its gauge, its segments, its hours.
	const kicker = $derived(
		settings && effective
			? [
					effective.open ? t('band.open') : t('band.closed'),
					gauge,
					t('band.segments', { n: settings.segments }),
					effective.scheduled ? t('band.schedule') : ''
				]
					.filter(Boolean)
					.join(' · ')
			: ''
	);

	useScene(() => (selected ? stage : null));
</script>

<svelte:head><title>{t('nav.dock')} · Fret</title></svelte:head>

{#snippet stage()}
	{#if selected}
		<ParcelScene
			file={selected}
			pkg={selectedPkg}
			door={selectedDoor}
			stamps={stampsOf(selected, selectedDoor)}
			caption={selectedDoor
				? `${t('scene.door', { n: String(selectedDoor).padStart(2, '0') })} · ${stageLabel(stageOf(selected))}`
				: stageLabel(stageOf(selected))}
			title={selected.name}
		>
			<p class="from">
				{t(entrusted(selected) ? 'scene.entrusted' : 'scene.from', {
					carrier: carrierTitle(selected.hoster),
					name: carrierTitle(selected.hoster)
				})}{#if selected.status === 'downloading' && (selected.speed > 0 || !entrusted(selected))},
					<span class="mono">{speed(selected.speed)}</span>{/if}
			</p>
			<dl class="sheet">
				<div>
					<dt>{t('package.title')}</dt>
					<dd>{selectedPkg ? shipmentName(selectedPkg) : NONE}</dd>
				</div>
				<div>
					<dt>{t('label.priority')}</dt>
					<dd>{selectedPkg ? priorityLabel(selectedPkg.priority) : NONE}</dd>
				</div>
				<div>
					<dt>{t('parcel.received')}</dt>
					<dd>
						{selected.size > 0
							? `${bytes(selected.received)} / ${bytes(selected.size)}`
							: bytes(selected.received)}
					</dd>
				</div>
			</dl>
			<div class="landing">
				{selected.status === 'finished' ? t('scene.landed') : t('scene.willLand')}
				<span class="mono"
					>{t('shipment.warehousePrefix')}{[
						shipmentDir(selectedPkg),
						selected.subdir,
						selected.name
					]
						.filter(Boolean)
						.join('/')}</span
				>
			</div>
			<a class="btn btn-sm open" href={resolve('/(app)/parcels/[id]', { id: selected.number })}
				>{t('dock.openParcel')}</a
			>
		</ParcelScene>
	{/if}
{/snippet}

{#if queue.loaded && queue.files.length === 0 && !held.length}
	<section class="empty" aria-labelledby="empty-title">
		<h1 class="display" id="empty-title">{t('dock.empty')}.</h1>
		<p>{t('dock.emptyHint')}</p>
		<a class="btn btn-primary" href={resolve('/(app)/shipments/new')}
			>{t('shipment.new')}<kbd>N</kbd></a
		>
	</section>
{:else}
	<ScreenTitle {kicker} title={t('dock.titleHead', { n: headline.n })} muted={headline.tail}>
		{#snippet lead()}
			{#each leadParts as part, i (i)}{#if part.fig}<span class="fig">{part.text}</span
					>{:else}{part.text}{/if}{/each}
		{/snippet}
	</ScreenTitle>

	{#if effective && !effective.open}
		<p class="note warn" role="status">
			<svg
				width="16"
				height="16"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				stroke-width="1.8"
				stroke-linecap="round"
				stroke-linejoin="round"
				aria-hidden="true"
				><path d="M12 9v4M12 17h.01" /><path
					d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"
				/></svg
			>
			{t('dock.closedNote')}
			{#if effective.scheduled}{t('dock.scheduledNote')}{/if}
		</p>
	{/if}

	{#if queue.error}<p class="alert" role="alert">{queue.error}</p>{/if}
	{#if error}<p class="alert" role="alert">{error}</p>{/if}

	{#if held.length}
		<section class="held" aria-labelledby="held-title">
			<h2 class="caps" id="held-title">
				<span>{t('collect.title')}</span><span>{t('collect.pending', { n: held.length })}</span>
			</h2>
			{#each held as p (p.id)}
				<div class="held-row">
					<div>
						<b>{shipmentName(p)}</b>
						<span class="mono"
							>{t('dock.parcels', { n: p.files.length })} · {[
								...new Set(p.files.map((f) => carrierTitle(f.hoster)))
							].join(', ')}</span
						>
					</div>
					<div class="held-actions">
						<button
							class="btn btn-primary btn-sm"
							type="button"
							disabled={confirming === p.id}
							onclick={() => confirmPackage(p.id)}>{t('shipment.ship')}</button
						>
						<button
							class="btn btn-ghost btn-sm"
							type="button"
							onclick={() => refusePackage(p.id, shipmentName(p))}>{t('collect.refuse')}</button
						>
					</div>
				</div>
			{/each}
		</section>
	{/if}

	{#if queue.loaded && doors.length}
		<!-- The doors, as the first section of the list: every door is a row, free ones too. -->
		<section class="stage" aria-labelledby="stage-doors">
			<h2 class="caps" id="stage-doors">
				<span>{t('stage.doors')}</span>
				<span class="mono">{active.length} / {doors.length}</span>
			</h2>
			{#each doors as file, i (file?.id ?? `free-${i}`)}
				<Door
					index={i + 1}
					{file}
					selected={!!file && file.id === selected?.id}
					onselect={() => file && (picked = file.id)}
				/>
			{/each}
		</section>
	{/if}

	{#if queue.loaded}
		<div class="stages">
			{#each stages as s (s)}
				{@const list = byStage[s]}
				<section class="stage" aria-labelledby="stage-{s}">
					<h2 class="caps" id="stage-{s}" class:bad={s === 'returns'}>
						<span>{stageLabel(s)}</span>
						<span class="right">
							{#if s === 'delivered' && storableCount > 0}
								<button class="btn btn-sm" type="button" disabled={storing} onclick={storeAll}
									>{t('dock.store', { n: storableCount })}</button
								>
							{/if}
							<span class="mono">{list.length}</span>
						</span>
					</h2>
					{#each list.slice(0, MAX_PER_STAGE) as file (file.id)}
						<ParcelCard
							{file}
							selected={file.id === selected?.id}
							onselect={() => (picked = file.id)}
						/>
					{/each}
					{#if list.length > MAX_PER_STAGE}
						<div class="more">{t('dock.more', { n: list.length - MAX_PER_STAGE })}</div>
					{/if}
				</section>
			{/each}
		</div>
	{/if}

	<footer class="actions">
		<a class="btn btn-primary" href={resolve('/(app)/shipments/new')}
			>{t('shipment.new')}<kbd>N</kbd></a
		>
		{#if settings}
			<button class="btn" type="button" onclick={toggleOpen} disabled={toggling}>
				{settings.open ? t('band.close') : t('band.openAction')}
			</button>
		{/if}
		{#if settings}
			<span class="foot"
				>{#each tParts( 'dock.arrivesIn', { dir: t('shipment.warehousePrefix') }, ['dir'] ) as part, i (i)}{#if part.fig}<span
							class="mono">{part.text}</span
						>{:else}{part.text}{/if}{/each}</span
			>
		{/if}
	</footer>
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
		max-width: 48ch;
	}
	.note {
		display: flex;
		align-items: center;
		gap: 8px;
		margin: 0;
		font-size: 14px;
		font-weight: 600;
	}
	.note.warn {
		color: var(--warn);
	}
	.held {
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: var(--r-lg);
		box-shadow: inset 0 1px 0 var(--highlight);
		padding: 16px 20px;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.held h2 {
		margin: 0;
		display: flex;
		justify-content: space-between;
	}
	.held-row {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 12px;
		flex-wrap: wrap;
		border-top: 1px solid var(--line);
		padding-top: 10px;
	}
	.held-row b {
		display: block;
		font-weight: 600;
	}
	.held-row .mono {
		font-size: 12px;
		color: var(--text-3);
	}
	.held-actions {
		display: flex;
		gap: 8px;
	}
	.stages {
		display: flex;
		flex-direction: column;
		gap: 22px;
	}
	.stage h2 {
		margin: 0;
		display: flex;
		justify-content: space-between;
		align-items: center;
		min-height: 32px;
		padding: 0 14px 4px;
	}
	.stage h2.bad {
		color: var(--err);
	}
	.stage h2 .right {
		display: flex;
		align-items: center;
		gap: 12px;
	}
	.stage h2 .mono {
		font-size: 11px;
		letter-spacing: 0;
	}
	.stage h2 .btn {
		text-transform: none;
		letter-spacing: -0.01em;
		color: var(--text);
	}
	.more {
		padding: 8px 14px;
		font-size: 13px;
		color: var(--text-3);
	}
	/* The actions follow the list, as in S.O.K. */
	.actions {
		display: flex;
		align-items: center;
		gap: 12px;
		flex-wrap: wrap;
	}
	.foot {
		margin-left: auto;
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
	}
	.foot .mono {
		color: var(--text);
	}

	/* The scene: details under the selected parcel's label. */
	.from {
		margin: 4px 0 20px;
		font-size: 15px;
		color: var(--text-2);
		text-align: center;
	}
	.from .mono {
		font-size: 15px;
		color: var(--text);
	}
	.landing {
		margin-top: 18px;
	}
	.open {
		flex: none;
		margin-top: 20px;
	}
	@media (max-width: 760px) {
		.foot {
			margin-left: 0;
		}
	}
</style>
