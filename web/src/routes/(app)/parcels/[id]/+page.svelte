<script lang="ts">
	import { shipmentDir, shipmentName } from '#lib/shipments.ts';
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import {
		api,
		ApiError,
		storable,
		type FileDetail,
		type FileView,
		type ProgressEvent
	} from '#lib/api.ts';
	import { queue } from '#lib/queue.svelte.ts';
	import { useScene } from '#lib/scene.svelte.ts';
	import {
		arrival,
		bytes,
		clock,
		clockSeconds,
		dateTime,
		day,
		eta,
		NONE,
		pct,
		percent,
		speed
	} from '#lib/format.ts';
	import { live } from '#lib/live.svelte.ts';
	import {
		canPause,
		canResume,
		atDoor,
		entrusted,
		priorityHint,
		priorityIds,
		priorityLabel,
		stageLabel,
		stageOf,
		statusLabel,
		toneOf,
		type Priority
	} from '#lib/statuses.ts';
	import { stampsFromHistory } from '#lib/stamps.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { i18n, t, tParts, type Key, type Part } from '#lib/i18n/index.svelte.ts';
	import { carrierTitle } from '#lib/carriers.svelte.ts';
	import { clientName, clients } from '#lib/clients.svelte.ts';
	import type { EventView } from '#lib/api.ts';
	import DownloadDetails from '#lib/components/DownloadDetails.svelte';
	import ParcelScene from '#lib/components/ParcelScene.svelte';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';

	let detail = $state<FileDetail | null>(null);
	let notFound = $state(false);
	let error = $state('');
	let busy = $state(false);

	const id = $derived(page.params.id ?? '');
	const file = $derived(detail?.file);

	async function load() {
		try {
			detail = await api.get<FileDetail>(`/files/${encodeURIComponent(id)}`);
			notFound = false;
		} catch (err) {
			if (err instanceof ApiError && err.status === 404) notFound = true;
			else error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		}
	}

	// Reload when the URL changes, then live tracking.
	$effect(() => {
		void id;
		detail = null;
		load();
	});

	const stops = [
		live.on('file.updated', (d) => {
			if ((d as FileView).id === detail?.file.id) load();
		}),
		live.on('progress', (d) => {
			const x = (d as ProgressEvent).files.find((f) => f.id === detail?.file.id);
			if (x && detail) {
				detail.file.received = x.received;
				detail.file.speed = x.speed;
			}
		}),
		live.on('file.removed', (d) => {
			if ((d as { id: number }).id === detail?.file.id) goto(resolve('/(app)'));
		})
	];
	// Segments are not in the stream: re-read them every second during transit.
	const poll = setInterval(() => {
		if (detail && detail.file.status === 'downloading') load();
	}, 1000);
	onDestroy(() => {
		stops.forEach((s) => s());
		clearInterval(poll);
	});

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

	const pause = () => act(() => api.post(`/files/${file!.id}/pause`));
	const resume = () => act(() => api.post(`/files/${file!.id}/resume`));
	// The client that carries it, named as the user named it.
	const client = $derived(file?.clientId ? clients.get(file.clientId) : undefined);
	const carriedBy = $derived(
		!file || !entrusted(file) ? '' : client ? clientName(client) : carrierTitle(file.hoster)
	);
	// A usenet client only shows the files of a download it has not finished.
	const inQueue = $derived(file?.status === 'downloading' || file?.status === 'paused');
	// Where it comes from: a link, or the .torrent or .nzb it was made of (kept under its fingerprint).
	const origin = $derived(
		file && !/^(https?|magnet):/i.test(file.url)
			? t(client?.kind === 'usenet' ? 'parcel.nzbFile' : 'parcel.torrentFile')
			: (file?.url ?? '')
	);
	async function removeWithFiles() {
		if (!file) return;
		if (!confirm(t('parcel.removeClientFiles', { number: file.number, name: carriedBy }))) return;
		await act(() => api.delete(`/files/${file.id}?client=files`));
		if (!error) await goto(resolve('/(app)'));
	}
	async function remove() {
		if (!file) return;
		const msg =
			file.status === 'finished'
				? t('parcel.removeDelivered', { number: file.number })
				: file.clientId
					? t('parcel.removeClientConfirm', { number: file.number, name: carriedBy })
					: file.forwarderId
						? t('parcel.removeForwarderConfirm', { number: file.number, name: carriedBy })
						: t('parcel.removeConfirm', { number: file.number });
		if (!confirm(msg)) return;
		await act(() => api.delete(`/files/${file.id}`));
		await goto(resolve('/(app)'));
	}

	const setPriority = (p: Priority) =>
		act(() => api.patch(`/packages/${detail!.package.id}`, { priority: p }));
	const toFront = () => act(() => api.patch(`/packages/${detail!.package.id}`, { position: 0 }));
	const pausePackage = () => act(() => api.post(`/packages/${detail!.package.id}/pause`));
	let unpackPassword = $state('');
	const retryUnpack = () =>
		act(() =>
			api.post(
				`/packages/${detail!.package.id}/unpack`,
				unpackPassword ? { password: unpackPassword } : {}
			)
		);
	const resumePackage = () => act(() => api.post(`/packages/${detail!.package.id}/resume`));
	// The shipment as the dock knows it (with all its parcels): can it go to the warehouse?
	const canStore = $derived.by(() => {
		const p = queue.packages.find((x) => x.id === detail?.package.id);
		return p ? storable(p) : false;
	});
	const storePackage = () => act(() => api.post(`/packages/${detail!.package.id}/store`));
	async function removePackage() {
		if (!detail) return;
		if (!confirm(t('package.removeConfirm', { name: shipmentName(detail.package) }))) return;
		await act(() => api.delete(`/packages/${detail!.package.id}`));
		await goto(resolve('/(app)'));
	}

	const p = $derived(file ? percent(file.received, file.size) : 0);

	// The door the parcel occupies, numbered as on the dock.
	const door = $derived.by(() => {
		if (!file || !atDoor(file)) return null;
		const active = queue.files.filter(atDoor).sort((a, b) => a.id - b.id);
		const i = active.findIndex((f) => f.id === file.id);
		return i >= 0 ? i + 1 : null;
	});

	// Title: the number, then where the parcel stands in the muted tone.
	const titleTail = $derived(
		file
			? t(
					(file.status === 'finished' && file.unpacked
						? 'parcel.state.unpacked'
						: `parcel.state.${file.status}`) as Key
				)
			: ''
	);
	const kicker = $derived(
		file && detail
			? [
					carrierTitle(file.hoster),
					file.debrid ? t('parcel.via', { name: file.debrid }) : '',
					t('parcel.kicker.registered', { date: dateTime(file.createdAt) })
				]
					.filter(Boolean)
					.join(' · ')
			: ''
	);
	const leadParts = $derived.by(() => {
		if (!file) return [] as Part[];
		const out: Part[] = [];
		if (file.size > 0 && file.status === 'finished')
			out.push(...tParts('parcel.lead.stored', { size: bytes(file.size) }, ['size']));
		else if (file.size > 0)
			out.push(
				...tParts(
					'parcel.lead.received',
					{ received: bytes(file.received), size: bytes(file.size) },
					['received', 'size']
				)
			);
		// At a forwarder, what remains is not the journey: the files still have to come here.
		if (file.status === 'downloading' && !file.forwarderId) {
			const at = arrival(file.size - file.received, file.speed);
			if (at !== NONE) {
				if (out.length) out.push({ text: ' ', fig: false });
				out.push(...tParts('parcel.lead.eta', { time: at }, ['time']));
			}
		}
		return out;
	});

	// History step in the chosen language; the server's English message as fallback.
	function eventText(ev: EventView): string {
		const key = `history.${ev.code}`;
		if (!ev.code || !i18n.has(key)) return ev.message;
		const args: Record<string, string> = { ...ev.args };
		for (const k of ['until', 'at']) if (args[k]) args[k] = clock(args[k]);
		return t(key, args);
	}
	const history = $derived(detail ? [...detail.history].reverse() : []);
	const connections = $derived(
		file?.status === 'downloading' ? (detail?.segments.filter((s) => s.active).length ?? 0) : 0
	);
	// Received parts of the file, in percent of its size. Without a size there is nothing to place.
	const pieces = $derived.by(() => {
		const segments = detail?.segments ?? [];
		const size = (segments.at(-1)?.end ?? -1) + 1;
		if (size <= 0) return [];
		return segments
			.filter((s) => s.received > 0)
			.map((s) => ({
				start: s.start,
				active: s.active && connections > 0,
				left: (s.start / size) * 100,
				width: (s.received / size) * 100
			}));
	});
	const toneClass = (ev: EventView) => toneOf(ev.status);

	useScene(() => (detail && file ? stage : null));
</script>

<svelte:head
	><title>{file ? `${file.number} · ${file.name}` : t('parcel.title')} · Fret</title></svelte:head
>

{#snippet stage()}
	{#if detail && file}
		<ParcelScene
			{file}
			pkg={detail.package}
			{door}
			stamps={stampsFromHistory(file, detail.history, door)}
			caption={door
				? `${t('scene.door', { n: String(door).padStart(2, '0') })} · ${stageLabel(stageOf(file))}`
				: stageLabel(stageOf(file))}
			title={file.name}
		>
			<p class="from">
				{#if carriedBy}
					{t('scene.entrusted', { name: carriedBy })}
				{:else}
					{t('scene.from', { carrier: carrierTitle(file.hoster) })}{#if file.debrid}
						{t('parcel.via', { name: file.debrid })}{/if}
				{/if}
			</p>
			<dl class="sheet">
				<div>
					<dt>{t('label.weight')}</dt>
					<dd>{file.size >= 0 ? bytes(file.size) : t('common.unknown')}</dd>
				</div>
				<div>
					<dt>{t('parcel.received')}</dt>
					<dd>{bytes(file.received)} · {pct(p)}</dd>
				</div>
				{#if file.status === 'downloading'}
					<div>
						<dt>{t('parcel.rateLeft')}</dt>
						<dd>{speed(file.speed)} · {eta(file.size - file.received, file.speed)}</dd>
					</div>
				{:else}
					<div>
						<dt>{t('parcel.attempts')}</dt>
						<dd>{file.attempts}</dd>
					</div>
				{/if}
			</dl>
			<div class="landing">
				{file.status === 'finished' ? t('scene.landed') : t('scene.willLand')}
				<span class="mono"
					>{t('shipment.warehousePrefix')}{[shipmentDir(detail.package), file.subdir, file.name]
						.filter(Boolean)
						.join('/')}</span
				>
			</div>
		</ParcelScene>
	{/if}
{/snippet}

<a class="crumb" href={resolve('/(app)')}>← {t('nav.dock')}</a>

{#if notFound}
	<section class="empty">
		<h1 class="display">{t('parcel.notFound')}.</h1>
		<p>{t('parcel.notFoundHint', { number: id })}</p>
		<a class="btn" href={resolve('/(app)')}>{t('nav.dock')}</a>
	</section>
{:else if detail && file}
	<ScreenTitle {kicker} title={file.number} muted={titleTail}>
		{#snippet lead()}
			{#each leadParts as part, i (i)}{#if part.fig}<span class="fig">{part.text}</span
					>{:else}{part.text}{/if}{/each}
		{/snippet}
	</ScreenTitle>

	{#if error}<p class="alert" role="alert">{error}</p>{/if}
	{#if file.error && file.error !== file.unpackError}
		<p class="alert"><span><b>{t('parcel.reason')}</b> {file.error}</span></p>
	{/if}

	{#if file.unpackError}
		<form
			class="panel unpack"
			onsubmit={(e) => {
				e.preventDefault();
				retryUnpack();
			}}
		>
			<b>{t('parcel.unpackPending')}</b>
			<span>{file.unpackError}</span>
			<div class="unpack-row">
				<label class="sr-only" for="unpack-pw">{t('parcel.archivePassword')}</label>
				<input
					id="unpack-pw"
					class="input"
					type="password"
					autocomplete="off"
					placeholder={t('parcel.archivePassword')}
					bind:value={unpackPassword}
				/>
				<button class="btn btn-primary" type="submit" disabled={busy}>{t('parcel.unpack')}</button>
			</div>
		</form>
	{/if}

	{#if client && file.remoteId && (client.kind === 'torrent' || inQueue)}
		<DownloadDetails
			{client}
			download={file.remoteId}
			locked={['verifying', 'extracting', 'finished'].includes(file.status)}
			ondepart={file.choosing ? () => api.post(`/files/${id}/resume`).then(load) : undefined}
		/>
	{/if}

	{#if file.forwarderId && file.choosing}
		<DownloadDetails
			forwarded={{ parcel: file.id, name: carriedBy }}
			ondepart={() => api.post(`/files/${id}/resume`).then(load)}
		/>
	{/if}

	<div class="cols">
		<div class="col">
			{#if detail.segments.length > 1 || (detail.segments.length && file.status === 'downloading')}
				<section aria-labelledby="segs-title">
					<h2 class="caps head" id="segs-title">
						<span>{t('parcel.segments')}</span>
						<span class="mono"
							>{connections ? t('parcel.connections', { n: connections }) : pct(p)}</span
						>
					</h2>
					<!-- The file from its first byte to its last: each piece fills up where it is received. -->
					<div class="map" role="img" aria-label="{t('parcel.received')} {pct(p)}">
						{#each pieces as s (s.start)}
							<i class:active={s.active} style:left="{s.left}%" style:width="{s.width}%"></i>
						{/each}
					</div>
				</section>
			{/if}

			<section aria-labelledby="pkg-title">
				<h2 class="caps head" id="pkg-title">
					<span>{t('package.title')} · {shipmentName(detail.package)}</span>
				</h2>
				{#if detail.package.storedAt}
					<p class="stored">
						{t('package.storedOn', { date: day(detail.package.storedAt) })}
						<a
							href="{resolve('/(app)/warehouse')}?q={encodeURIComponent(
								detail.package.name || file.number
							)}">{t('package.seeInWarehouse')}</a
						>
					</p>
				{:else}
					<div class="caps sub">{t('label.priority')}</div>
					<div class="prio" role="radiogroup" aria-label={t('label.priority')}>
						{#each priorityIds as pr (pr)}
							<button
								class="btn btn-sm"
								type="button"
								role="radio"
								aria-checked={detail.package.priority === pr}
								disabled={busy}
								onclick={() => setPriority(pr)}>{priorityLabel(pr)}</button
							>
						{/each}
					</div>
					<p class="hint">
						{t('priority.line', {
							label: priorityLabel(detail.package.priority),
							hint: priorityHint(detail.package.priority)
						})}
					</p>
					<div class="pkg-actions">
						{#if canStore}
							<button class="btn btn-sm" type="button" onclick={storePackage} disabled={busy}>
								{t('package.store')}
							</button>
						{/if}
						<button class="btn btn-sm" type="button" onclick={toFront} disabled={busy}>
							{t('package.toFront')}
						</button>
						<button class="btn btn-sm" type="button" onclick={pausePackage} disabled={busy}>
							{t('package.blockAll')}
						</button>
						<button class="btn btn-sm" type="button" onclick={resumePackage} disabled={busy}>
							{t('package.unblockAll')}
						</button>
						<button
							class="btn btn-sm btn-danger"
							type="button"
							onclick={removePackage}
							disabled={busy}
						>
							{t('package.remove')}
						</button>
					</div>
				{/if}
			</section>
		</div>

		<div class="col">
			<section aria-labelledby="hist-title">
				<h2 class="caps head" id="hist-title"><span>{t('parcel.history')}</span></h2>
				<ol class="timeline">
					{#each history as ev, i (i)}
						<li class="ev tone-{toneClass(ev)}" class:now={i === 0}>
							<span class="mono t" title={dateTime(ev.at)}>{clockSeconds(ev.at)}</span>
							<div>
								<b>{eventText(ev)}</b>
								{#if eventText(ev) !== statusLabel(ev.status)}<span>{statusLabel(ev.status)}</span
									>{/if}
							</div>
						</li>
					{/each}
				</ol>
			</section>

			<section aria-labelledby="origin-title">
				<h2 class="caps sub" id="origin-title">{t('parcel.origin').replace(/\s*:\s*$/, '')}</h2>
				{#if origin === file.url && !entrusted(file)}
					<!-- External link to the carrier: resolve() only applies to Fret's routes. -->
					<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -->
					<a class="mono url" href={file.url} rel="noreferrer noopener" target="_blank"
						>{file.url}</a
					>
				{:else}
					<span class="mono url">{origin}</span>
				{/if}
			</section>
		</div>
	</div>

	<footer class="actions">
		{#if canResume(file.status) && !file.choosing}
			<button class="btn btn-primary" type="button" onclick={resume} disabled={busy}>
				{file.status === 'paused' ? t('parcel.unblock') : t('parcel.resend')}
			</button>
		{/if}
		{#if canPause(file.status)}
			<button class="btn" type="button" onclick={pause} disabled={busy}>
				<svg
					width="16"
					height="16"
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					stroke-width="1.5"
					stroke-linecap="round"
					aria-hidden="true"><path d="M9 5v14M15 5v14" /></svg
				>
				{t('parcel.block')}
			</button>
		{/if}
		<button class="btn btn-danger" type="button" onclick={remove} disabled={busy}>
			<svg
				width="16"
				height="16"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				stroke-width="1.5"
				stroke-linecap="round"
				stroke-linejoin="round"
				aria-hidden="true"><path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3" /></svg
			>
			{file.status === 'finished' ? t('parcel.removeFromDock') : t('common.delete')}
		</button>
		{#if file.clientId && file.status !== 'finished'}
			<button class="btn btn-danger" type="button" onclick={removeWithFiles} disabled={busy}>
				{t('parcel.deleteWithFiles')}
			</button>
		{/if}
	</footer>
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
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 12px;
		padding: 48px 0;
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
	.unpack {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.unpack span {
		color: var(--text-2);
		font-size: 14px;
	}
	.unpack-row {
		display: flex;
		gap: 10px;
	}
	.cols {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 48px;
		align-items: start;
	}
	.col {
		display: flex;
		flex-direction: column;
		gap: 32px;
		min-width: 0;
	}
	.head {
		margin: 0;
		display: flex;
		justify-content: space-between;
		padding-bottom: 10px;
		border-bottom: 1px solid var(--line);
	}
	.head .mono {
		font-size: 11px;
		letter-spacing: 0;
	}
	.sub {
		margin: 16px 0 10px;
	}
	.map {
		position: relative;
		height: 12px;
		margin-top: 14px;
		overflow: hidden;
		border-radius: 3px;
		background: var(--track);
	}
	.map i {
		position: absolute;
		inset-block: 0;
		background: var(--accent);
		transition: width 1s linear;
	}
	/* Where a connection is writing now. */
	.map .active {
		border-right: 2px solid var(--text);
	}
	@media (prefers-reduced-motion: reduce) {
		.map i {
			transition: none;
		}
	}
	.prio {
		display: flex;
		gap: 8px;
		flex-wrap: wrap;
	}
	.prio [aria-checked='true'] {
		background: var(--accent-soft);
		color: var(--accent-text);
		box-shadow: none;
	}
	.hint {
		margin: 8px 0 0;
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
	}
	.pkg-actions {
		margin-top: 16px;
		display: flex;
		gap: 8px;
		flex-wrap: wrap;
	}
	.stored {
		margin: 12px 0 0;
		font-size: 14px;
		color: var(--text-2);
	}
	.timeline {
		list-style: none;
		margin: 0;
		padding: 0;
	}
	.ev {
		display: flex;
		gap: 16px;
		padding: 10px 0;
		border-bottom: 1px solid var(--line);
	}
	.ev .t {
		width: 64px;
		flex: none;
		font-size: 12px;
		line-height: 22px;
		color: var(--text-3);
	}
	.ev b {
		display: block;
		font-weight: 600;
	}
	.ev span {
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
	}
	.ev.now.tone-transit b {
		color: var(--accent-text);
	}
	.ev.now.tone-ok b {
		color: var(--ok);
	}
	.ev.now.tone-ko b {
		color: var(--err);
	}
	.ev.now.tone-notice b,
	.ev.now.tone-customs b {
		color: var(--warn);
	}
	.url {
		font-size: 12px;
		line-height: 18px;
		color: var(--text-2);
		word-break: break-all;
	}
	/* The actions follow the list, as in S.O.K. */
	.actions {
		display: flex;
		gap: 12px;
		flex-wrap: wrap;
	}
	/* Scene details */
	.from {
		margin: 4px 0 20px;
		font-size: 15px;
		color: var(--text-2);
		text-align: center;
	}
	.landing {
		margin-top: 18px;
	}
	@media (max-width: 900px) {
		.cols {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
