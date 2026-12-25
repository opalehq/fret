<script lang="ts">
	import { untrack } from 'svelte';
	import {
		api,
		ApiError,
		type ClientView,
		type DownloadFile,
		type FilePriority,
		type PeerView,
		type TrackerView
	} from '#lib/api.ts';
	import { clientName } from '#lib/clients.svelte.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { bytes, pct, speed } from '#lib/format.ts';
	import { t, type Key } from '#lib/i18n/index.svelte.ts';
	import ToneIcon from './ToneIcon.svelte';

	// What is inside a download, or a torrent a forwarder holds until its files are chosen: its files and, for a torrent, its trackers and its peers, read in its client while the
	// section is on screen.
	let {
		client,
		download = '',
		forwarded,
		locked = false,
		ondepart
	}: {
		client?: ClientView;
		download?: string;
		/** Instead of a client: the parcel of the torrent, and its forwarder. */
		forwarded?: { parcel: number; name: string };
		/** The files are stored already: they are shown, not chosen. */
		locked?: boolean;
		/** Set while the parcel waits for its files to be chosen: lets it leave. */
		ondepart?: () => Promise<unknown>;
	} = $props();

	const REFRESH = 3000;
	const MAX_ROWS = 100;
	type Tab = 'files' | 'trackers' | 'peers';
	const torrent = $derived(client?.kind !== 'usenet');
	const tabs = $derived<Tab[]>(client && torrent ? ['files', 'trackers', 'peers'] : ['files']);
	// A usenet client only lists the files of what it has not finished: without any, nothing shows.
	const title = $derived(t(torrent ? 'details.title' : 'details.titleNzb'));

	let tab = $state<Tab>('files');
	let files = $state<DownloadFile[] | null>(null);
	let trackers = $state<TrackerView[] | null>(null);
	let peers = $state<PeerView[] | null>(null);
	let gone = $state(false);
	let unread = $state(''); // why the last reading failed
	let error = $state(''); // why the last action failed
	let busy = $state(false);
	let all = $state(false);

	const name = $derived(forwarded?.name ?? (client ? clientName(client) : ''));
	const base = $derived(
		forwarded
			? `/files/${forwarded.parcel}`
			: `/clients/${client?.id}/downloads/${encodeURIComponent(download)}`
	);
	const list = $derived(forwarded ? 'contents' : 'files');

	async function load() {
		const from = () => `${base}/${tab === 'files' ? list : tab}`;
		const asked = from();
		const what = tab;
		try {
			const res = await api.get<{
				files?: DownloadFile[];
				trackers?: TrackerView[];
				peers?: PeerView[];
			}>(asked);
			if (asked !== from()) return;
			if (what === 'files') files = res.files ?? [];
			else if (what === 'trackers') trackers = res.trackers ?? [];
			else peers = res.peers ?? [];
			gone = false;
			unread = '';
		} catch (err) {
			if (asked !== from()) return;
			gone = err instanceof ApiError && err.status === 404;
			unread = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		}
	}
	// Another download: nothing of the previous one stays.
	$effect(() => {
		void base;
		untrack(() => {
			files = trackers = peers = null;
			draft = {};
			editing = null;
			gone = all = false;
			error = '';
		});
	});
	$effect(() => {
		void base;
		void tab;
		untrack(() => void load());
		const timer = setInterval(() => {
			if (!document.hidden) void load();
		}, REFRESH);
		return () => clearInterval(timer);
	});

	/** refused: what to say when the server does not accept what was typed. */
	async function act(fn: () => Promise<unknown>, refused = ''): Promise<boolean> {
		busy = true;
		error = '';
		try {
			await fn();
			await load();
			return true;
		} catch (err) {
			if (refused && err instanceof ApiError && err.code === 'invalid_input') error = refused;
			else error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
			return false;
		} finally {
			busy = false;
		}
	}

	// ---------- Files: changed here first, then sent together. ----------
	let draft = $state<Record<number, FilePriority>>({});
	const priorities = $derived<FilePriority[]>(client?.priorities ?? ['normal', 'high', 'max']);
	const turn = (f: DownloadFile) => draft[f.index] ?? f.priority;
	const chosen = $derived((files ?? []).filter((f) => turn(f) !== 'skip'));
	const changes = $derived((files ?? []).filter((f) => turn(f) !== f.priority));
	const weight = $derived(chosen.reduce((n, f) => n + Math.max(0, f.size), 0));
	const choosable = $derived(!locked && (files?.length ?? 0) > 1);

	const take = (f: DownloadFile, on: boolean) =>
		(draft[f.index] = on ? (f.priority === 'skip' ? 'normal' : f.priority) : 'skip');
	const takeAll = (on: boolean) => files?.forEach((f) => take(f, on));
	const send = async () => {
		if (changes.length)
			await api.patch(`${base}/${list}`, {
				files: changes.map((f) => ({ index: f.index, priority: turn(f) }))
			});
	};
	const apply = async () => {
		// A usenet client forgets the files it is asked to leave out.
		if (!torrent && !confirm(t('details.skipConfirm', { n: changes.length, name }))) return;
		if (await act(send)) draft = {};
	};
	const depart = async () => {
		if (
			await act(async () => {
				await send();
				await ondepart?.();
			})
		)
			draft = {};
	};
	// The folder every file is in bears the name of the torrent: it goes without saying.
	const root = $derived.by(() => {
		const first = files?.[0]?.path ?? '';
		const dir = first.slice(0, first.indexOf('/') + 1);
		return dir && files!.every((f) => f.path.startsWith(dir)) ? dir : '';
	});
	const folder = (p: string) => p.slice(root.length, p.lastIndexOf('/') + 1);
	const leaf = (p: string) => p.slice(p.lastIndexOf('/') + 1);

	// ---------- Trackers ----------
	let added = $state('');
	let editing = $state<{ url: string; to: string } | null>(null);
	// The address often holds the key of the user: only its host shows.
	const host = (url: string) => {
		try {
			return new URL(url).host || url;
		} catch {
			return url;
		}
	};
	const words = (s: string) => s.split(/\s+/).filter(Boolean);
	async function addTrackers(e: SubmitEvent) {
		e.preventDefault();
		const urls = words(added);
		if (await act(() => api.post(`${base}/trackers`, { urls }), t('details.trackerBad')))
			added = '';
	}
	async function editTracker(e: SubmitEvent) {
		e.preventDefault();
		const x = editing;
		if (!x) return;
		const save = () => api.patch(`${base}/trackers`, { url: x.url, newUrl: x.to });
		if (await act(save, t('details.trackerBad'))) editing = null;
	}
	function removeTracker(x: TrackerView) {
		if (!confirm(t('details.trackerRemoveConfirm', { host: host(x.url) }))) return;
		void act(() => api.post(`${base}/trackers/remove`, { url: x.url }));
	}
	const reannounce = () => act(() => api.post(`${base}/reannounce`));

	// ---------- Peers ----------
	let addedPeers = $state('');
	async function addPeers(e: SubmitEvent) {
		e.preventDefault();
		let n = 0;
		const ok = await act(async () => {
			n = (await api.post<{ added: number }>(`${base}/peers`, { peers: words(addedPeers) })).added;
		}, t('details.peerBad'));
		if (!ok) return;
		if (n) addedPeers = '';
		else error = t('details.peersRefused');
	}
	function ban(p: PeerView) {
		if (!confirm(t('details.banConfirm', { ip: p.ip, name }))) return;
		void act(() => api.post(`/clients/${client?.id}/peers/ban`, { ip: p.ip }));
	}
	const cut = <T,>(list: T[]) => (all ? list : list.slice(0, MAX_ROWS));
</script>

{#snippet more(n: number)}
	{#if !all && n > MAX_ROWS}
		<button class="btn btn-sm btn-ghost more" type="button" onclick={() => (all = true)}
			>{t('details.showAll', { n })}</button
		>
	{/if}
{/snippet}

{#if !gone && (torrent || files?.length)}
	<section aria-label={title}>
		<div class="bar">
			<div class="words" role="tablist" aria-label={title}>
				{#each tabs as x (x)}
					<button
						class="tab"
						type="button"
						role="tab"
						id="tab-{x}"
						aria-selected={tab === x}
						aria-controls="details-panel"
						onclick={() => {
							tab = x;
							all = false;
							error = '';
						}}>{t(`details.${x}`)}</button
					>
				{/each}
			</div>
			{#if tab === 'files' && files?.length}
				<span class="mono count"
					>{t('details.chosen', { n: chosen.length, total: files.length })} · {bytes(weight)}</span
				>
			{:else if tab === 'trackers'}
				<button class="btn btn-sm" type="button" disabled={busy} onclick={reannounce}
					>{t('details.reannounce')}</button
				>
			{/if}
		</div>

		<div id="details-panel" role="tabpanel" aria-labelledby="tab-{tab}">
			{#if error}<p class="alert" role="alert">{error}</p>
			{:else if unread}<p class="note">{unread}</p>{/if}

			{#if tab === 'files' && files}
				{#if !files.length}
					<p class="note">{t('details.filesUnknown', { name })}</p>
				{:else}
					{#if ondepart}<p class="note">{t('details.chooseHint')}</p>
					{:else if locked}<p class="note">{t('details.locked')}</p>{/if}
					{#if choosable}
						<div class="picks">
							<button class="btn btn-sm" type="button" onclick={() => takeAll(true)}
								>{t('details.all')}</button
							>
							<button class="btn btn-sm" type="button" onclick={() => takeAll(false)}
								>{t('details.nothing')}</button
							>
						</div>
					{/if}
					<ul>
						{#each cut(files) as f (f.index)}
							{@const out = turn(f) === 'skip'}
							<li class:out>
								<label class="main">
									{#if choosable}
										<input
											type="checkbox"
											checked={!out}
											disabled={busy}
											onchange={(e) => take(f, e.currentTarget.checked)}
										/>
									{/if}
									<span class="text">
										<span class="name" title={f.path}
											><span class="dir">{folder(f.path)}</span>{leaf(f.path)}</span
										>
										<span class="mono sub"
											>{[
												f.size >= 0 ? bytes(f.size) : '',
												out ? t('details.priority.skip') : client ? pct(f.progress * 100) : ''
											]
												.filter(Boolean)
												.join(' · ')}</span
										>
									</span>
								</label>
								{#if choosable && client && torrent && !out}
									<select
										class="input turn"
										class:usual={turn(f) === 'normal'}
										aria-label="{t('label.priority')} · {f.path}"
										value={turn(f)}
										disabled={busy}
										onchange={(e) => (draft[f.index] = e.currentTarget.value as FilePriority)}
									>
										{#each priorities as p (p)}
											<option value={p}>{t(`details.priority.${p}` as Key)}</option>
										{/each}
									</select>
								{/if}
							</li>
						{/each}
					</ul>
					{@render more(files.length)}
					{#if ondepart || changes.length}
						<div class="apply">
							{#if ondepart}
								<button
									class="btn btn-primary"
									type="button"
									disabled={busy || !chosen.length}
									onclick={depart}>{t('details.depart', { n: chosen.length })}</button
								>
							{:else}
								<button
									class="btn btn-sm btn-primary"
									type="button"
									disabled={busy || !chosen.length}
									onclick={apply}>{t('details.apply')}</button
								>
								<button
									class="btn btn-sm"
									type="button"
									disabled={busy}
									onclick={() => (draft = {})}>{t('common.cancel')}</button
								>
							{/if}
							{#if !chosen.length}<span class="note">{t('details.keepOne')}</span>{/if}
						</div>
					{/if}
				{/if}
			{:else if tab === 'trackers' && trackers}
				<ul>
					{#each cut(trackers) as x (x.url)}
						<li>
							{#if editing?.url === x.url}
								<form class="one" onsubmit={editTracker}>
									<!-- svelte-ignore a11y_autofocus -->
									<input
										class="input mono"
										aria-label={t('client.address')}
										bind:value={editing.to}
										autofocus
										spellcheck="false"
										autocapitalize="off"
										onkeydown={(e) => e.key === 'Escape' && (editing = null)}
									/>
									<button class="btn btn-sm btn-primary" type="submit" disabled={busy}
										>{t('common.save')}</button
									>
									<button class="btn btn-sm" type="button" onclick={() => (editing = null)}
										>{t('common.cancel')}</button
									>
								</form>
							{:else}
								<span class="main">
									<span class="text">
										<span class="name">{host(x.url)}</span>
										<span class="mono sub"
											>{[
												x.message,
												x.seeds >= 0 && x.state !== 'off' ? t('details.seeds', { n: x.seeds }) : '',
												x.peers >= 0 && x.state !== 'off'
													? t('details.leeches', { n: x.peers })
													: ''
											]
												.filter(Boolean)
												.join(' · ')}</span
										>
									</span>
								</span>
								<span class="state" class:ko={x.state === 'failing'}
									>{#if x.state === 'failing'}<ToneIcon tone="ko" />{/if}{t(
										`details.tracker.${x.state}` as Key
									)}</span
								>
								{#if !x.builtIn}
									<span class="acts">
										<button
											class="btn btn-sm btn-ghost"
											type="button"
											disabled={busy}
											onclick={() => (editing = { url: x.url, to: x.url })}
											>{t('client.edit')}</button
										>
										<button
											class="btn btn-sm btn-ghost"
											type="button"
											disabled={busy}
											onclick={() => removeTracker(x)}>{t('details.remove')}</button
										>
									</span>
								{/if}
							{/if}
						</li>
					{/each}
				</ul>
				{@render more(trackers.length)}
				<form class="one add" onsubmit={addTrackers}>
					<input
						class="input mono"
						aria-label={t('details.trackerAdd')}
						placeholder="https://…  udp://…"
						bind:value={added}
						spellcheck="false"
						autocapitalize="off"
					/>
					<button class="btn btn-sm" type="submit" disabled={busy || !added.trim()}
						>{t('details.trackerAdd')}</button
					>
				</form>
			{:else if tab === 'peers' && peers}
				{#if !peers.length && !unread}<p class="note">{t('details.peerNone')}</p>{/if}
				<ul>
					{#each cut(peers) as p (p.address)}
						<li>
							<span class="main">
								<span class="text">
									<span class="mono name">{p.address}</span>
									<span class="mono sub"
										>{[p.client, p.country.toUpperCase(), pct(p.progress * 100)]
											.filter(Boolean)
											.join(' · ')}</span
									>
								</span>
							</span>
							<span class="mono rates">
								{#if p.speed > 0}<span>↓ {speed(p.speed)}</span>{/if}
								{#if p.upSpeed > 0}<span>↑ {speed(p.upSpeed)}</span>{/if}
							</span>
							{#if p.ip && client?.editPeers}
								<span class="acts">
									<button
										class="btn btn-sm btn-ghost"
										type="button"
										disabled={busy}
										onclick={() => ban(p)}>{t('details.ban')}</button
									>
								</span>
							{/if}
						</li>
					{/each}
				</ul>
				{@render more(peers.length)}
				{#if client?.editPeers}<form class="one add" onsubmit={addPeers}>
						<input
							class="input mono"
							aria-label={t('details.peerAdd')}
							placeholder="203.0.113.5:51413"
							bind:value={addedPeers}
							spellcheck="false"
							autocapitalize="off"
						/>
						<button class="btn btn-sm" type="submit" disabled={busy || !addedPeers.trim()}
							>{t('details.peerAdd')}</button
						>
					</form>{/if}
			{/if}
		</div>
	</section>
{/if}

<style>
	.bar {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px 16px;
		flex-wrap: wrap;
		min-height: 42px;
		padding-bottom: 10px;
		border-bottom: 1px solid var(--line);
	}
	.words {
		display: flex;
		gap: 18px;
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
	.tab[aria-selected='true'] {
		color: var(--text);
	}
	.count {
		font-size: 12px;
		color: var(--text-3);
	}
	.alert {
		margin-top: 12px;
	}
	.note {
		margin: 12px 0 0;
		font-size: 14px;
		line-height: 20px;
		color: var(--text-2);
	}
	.picks {
		display: flex;
		gap: 8px;
		margin-top: 12px;
	}
	ul {
		list-style: none;
		margin: 4px 0 0;
		padding: 0;
	}
	li {
		display: flex;
		align-items: center;
		gap: 8px 14px;
		min-height: 54px;
		padding: 7px 0;
		border-bottom: 1px solid var(--line);
	}
	.main {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 12px;
	}
	label.main {
		cursor: pointer;
	}
	label.main:not(:has(input)) {
		cursor: default;
	}
	input[type='checkbox'] {
		flex: none;
		width: 18px;
		height: 18px;
		margin: 0;
		accent-color: var(--accent);
		cursor: inherit;
	}
	.text {
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.name {
		font-size: 14px;
		line-height: 19px;
		overflow-wrap: anywhere;
	}
	.mono.name {
		font-size: 13px;
	}
	.dir {
		color: var(--text-3);
	}
	.sub {
		font-size: 12px;
		line-height: 16px;
		color: var(--text-3);
		overflow-wrap: anywhere;
	}
	.sub:empty {
		display: none;
	}
	.out .name {
		color: var(--text-3);
	}
	.turn {
		flex: none;
		width: auto;
		height: 32px;
		padding: 0 8px;
		font-size: 13px;
		border-radius: var(--r);
	}
	/* Quiet until a file gets another turn. */
	.turn.usual:not(:focus) {
		border-color: transparent;
		background-color: transparent;
		color: var(--text-3);
	}
	.state {
		flex: none;
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 13px;
		color: var(--text-2);
	}
	.state.ko {
		font-weight: 600;
		color: var(--err);
	}
	.rates {
		flex: none;
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		font-size: 12px;
	}
	.acts {
		flex: none;
		display: flex;
		margin-right: -12px;
	}
	.one {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 8px;
	}
	.one .input {
		flex: 1;
		min-width: 0;
		padding: 6px 10px;
		font-size: 13px;
	}
	.add {
		margin-top: 12px;
	}
	.more {
		margin-top: 8px;
	}
	.apply {
		margin-top: 14px;
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}
	.apply .note {
		margin: 0 0 0 6px;
	}
	/* iPhone zooms on a field under 16px. */
	@media (max-width: 699px) {
		.one .input,
		.turn {
			font-size: 16px;
		}
		.dir {
			display: block;
		}
		li:has(.acts) {
			flex-wrap: wrap;
		}
		li:has(.acts) .main {
			flex-basis: 60%;
		}
		li .acts {
			margin-left: auto;
		}
		.one {
			flex-wrap: wrap;
		}
		.one .input {
			flex-basis: 100%;
		}
	}
</style>
