<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import {
		api,
		ApiError,
		type Aisle,
		type AisleSettings,
		type CheckResult,
		type ClientView,
		type FileView,
		type PackageView
	} from '#lib/api.ts';
	import { bytes, NONE } from '#lib/format.ts';
	import { useScene } from '#lib/scene.svelte.ts';
	import { shipmentDir } from '#lib/shipments.ts';
	import { priorityHint, priorityIds, priorityLabel, type Priority } from '#lib/statuses.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { t } from '#lib/i18n/index.svelte.ts';
	import { carrierTitle, torrentForwarders } from '#lib/carriers.svelte.ts';
	import { clientName, clients } from '#lib/clients.svelte.ts';
	import { queue } from '#lib/queue.svelte.ts';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';
	import ToneIcon from '#lib/components/ToneIcon.svelte';
	import ParcelScene from '#lib/components/ParcelScene.svelte';

	let text = $state('');
	let name = $state('');
	let dir = $state('');
	let priority = $state<Priority>('standard');
	let password = $state('');
	let busy = $state(false);
	let error = $state('');

	// Where the shipment goes: the rules of the aisles, one aisle (its place in the list), or a folder
	// typed in. Without any aisle there is only the folder.
	let aisles = $state<Aisle[]>([]);
	let place = $state<'auto' | 'other' | number>('other');
	const aisle = $derived(typeof place === 'number' ? aisles[place] : undefined);
	const auto = $derived(place === 'auto');
	const target = $derived(aisle ? aisle.dir : auto ? '' : dir.trim());
	onMount(async () => {
		const res = await api.get<AisleSettings>('/settings/aisles').catch(() => null);
		if (!res?.aisles.length) return;
		aisles = res.aisles;
		if (!dir.trim()) place = 'auto';
	});

	interface Parsed {
		url: string;
		name: string;
		host: string;
		/** What carries it, instead of a carrier: a client of this kind, or a forwarder for a torrent. */
		by?: Kind;
		file?: boolean;
	}

	// Torrents and .nzb files travel with a client of their kind, torrents with a forwarder too: the default
	// one, or the one picked here.
	interface Hand {
		id: number;
		name: string;
		forwarder: boolean;
	}
	const key = (h: Hand) => (h.forwarder ? 'f' : 'c') + h.id;
	type Kind = ClientView['kind'];
	const kinds: Kind[] = ['torrent', 'usenet'];
	let choice = $state<Partial<Record<Kind, string>>>({});
	const byClient = (kind: Kind): Hand[] =>
		clients.able(kind).map((c) => ({ id: c.id, name: clientName(c), forwarder: false }));
	const able = $derived.by(() => {
		const own = byClient('torrent');
		const forwarders = torrentForwarders().map((f) => ({ ...f, forwarder: true }));
		const clientFirst = queue.state?.settings.torrentsBy === 'client';
		return {
			torrent: clientFirst ? [...own, ...forwarders] : [...forwarders, ...own],
			usenet: byClient('usenet')
		};
	});
	const carrier = (kind: Kind) => able[kind].find((h) => key(h) === choice[kind]) ?? able[kind][0];
	const has = (kind: Kind) => items.some((l) => l.by === kind);

	// The .torrent and .nzb files added to the shipment, kept as base64 until they are sent.
	interface Attached {
		key: string;
		name: string;
		by: Kind;
		data: string;
	}
	let attached = $state<Attached[]>([]);
	const extension = (by: Kind) => (by === 'usenet' ? '.nzb' : '.torrent');
	let picker = $state<HTMLInputElement>();
	let dragging = $state(false);
	let choose = $state(false); // the files of the torrents are chosen before they leave

	const readBase64 = (f: File) =>
		new Promise<string>((done, fail) => {
			const r = new FileReader();
			r.onload = () => done(String(r.result).replace(/^[^,]*,/, ''));
			r.onerror = () => fail(r.error);
			r.readAsDataURL(f);
		});
	async function attach(list: FileList | null | undefined) {
		error = '';
		for (const f of list ?? []) {
			const [, stem, ext] = /^(.*)\.(torrent|nzb)$/i.exec(f.name) ?? [];
			if (!ext) {
				error = t('shipment.badTorrent', { name: f.name });
				continue;
			}
			const key = `${f.name}:${f.size}:${f.lastModified}`;
			if (attached.some((x) => x.key === key)) continue;
			const by = ext.toLowerCase() === 'nzb' ? 'usenet' : 'torrent';
			attached.push({ key, name: stem, by, data: await readBase64(f) });
		}
		if (picker) picker.value = '';
	}
	const carriesFiles = (e: DragEvent) => !!e.dataTransfer?.types.includes('Files');
	function onDrag(e: DragEvent) {
		if (!carriesFiles(e)) return;
		e.preventDefault();
		dragging = true;
	}
	function onDrop(e: DragEvent) {
		if (!carriesFiles(e)) return;
		e.preventDefault();
		dragging = false;
		void attach(e.dataTransfer?.files);
	}

	// Same rule as the server (queue.ParseLinks): http(s) links and magnets, no duplicates, the rest
	// is ignored.
	const parsed = $derived.by(() => {
		const links: Parsed[] = [];
		// Variables local to the computation: no reactivity needed.
		// eslint-disable-next-line svelte/prefer-svelte-reactivity
		const seen = new Set<string>();
		let ignored = 0;
		for (const tok of text.split(/\s+/).filter(Boolean)) {
			let u: URL;
			try {
				u = new URL(tok);
			} catch {
				ignored++;
				continue;
			}
			if (u.protocol === 'magnet:') {
				if (seen.has(tok)) continue;
				seen.add(tok);
				const name = u.searchParams.get('dn')?.trim() || t('shipment.magnet');
				links.push({ url: tok, name, host: '', by: 'torrent' });
				continue;
			}
			if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.hostname) {
				ignored++;
				continue;
			}
			// The #fragment is kept, as on the server: some carriers put the decryption key there (MEGA).
			if (seen.has(u.href)) continue;
			seen.add(u.href);
			const last = decodeURIComponent(u.pathname.split('/').filter(Boolean).pop() ?? '');
			links.push({
				url: u.href,
				name: last || t('shipment.nameAtDeparture'),
				host: u.hostname.replace(/^www\./, '')
			});
		}
		return { links, ignored };
	});

	// Everything the shipment is made of, the files last as they came.
	const items = $derived<Parsed[]>([
		...parsed.links,
		...attached.map((f) => ({ url: f.key, name: f.name, host: '', by: f.by, file: true }))
	]);
	// Without a client of their kind, they cannot leave.
	const stranded = $derived(items.filter((l) => l.by && !carrier(l.by)));

	// Links are checked with the carriers 0.7 s after the last keystroke.

	let checks = $state(new Map<string, CheckResult>());
	let checking = $state(false);
	let checkTimer: ReturnType<typeof setTimeout> | undefined;
	let checkSeq = 0;
	$effect(() => {
		const urls = parsed.links
			.filter((l) => !l.by)
			.map((l) => l.url)
			.filter((u) => !checks.has(u));
		clearTimeout(checkTimer);
		if (!urls.length) return;
		checkTimer = setTimeout(async () => {
			const seq = ++checkSeq;
			checking = true;
			try {
				const res = await api.post<{ results: CheckResult[] }>('/links/check', {
					links: urls.slice(0, 100)
				});
				// eslint-disable-next-line svelte/prefer-svelte-reactivity
				const next = new Map(checks);
				for (const r of res.results) next.set(r.url, r);
				checks = next;
			} catch {
				// indicative check: shipping is still possible
			} finally {
				if (seq === checkSeq) checking = false;
			}
		}, 700);
		return () => clearTimeout(checkTimer);
	});

	const offline = $derived(parsed.links.filter((l) => checks.get(l.url)?.online === 'offline'));
	const sendable = $derived(
		items.filter((l) => (l.by ? !!carrier(l.by) : checks.get(l.url)?.online !== 'offline'))
	);
	const totalSize = $derived(
		sendable.reduce((n, l) => {
			const s = checks.get(l.url)?.size ?? -1;
			return s > 0 ? n + s : n;
		}, 0)
	);
	const count = $derived(sendable.length);
	const hosts = $derived([
		...new Set(
			items
				.filter((l) => !l.by || carrier(l.by))
				.map((l) =>
					l.by ? carrier(l.by)!.name : carrierTitle(checks.get(l.url)?.hoster || l.host)
				)
		)
	]);
	const defaultName = $derived(
		count === 1
			? sendable[0].name
			: count > 1
				? t('shipment.defaultName', { n: count })
				: t('shipment.new')
	);

	async function ship(e: SubmitEvent) {
		e.preventDefault();
		if (!count) return;
		busy = true;
		error = '';
		const hands = kinds.filter(has).flatMap((k) => carrier(k) ?? []);
		try {
			await api.post<PackageView>('/packages', {
				name,
				// "." is the root chosen by hand: an empty folder leaves the choice to the aisles.
				dir: aisle || auto ? '' : target || (aisles.length ? '.' : ''),
				aisle: aisle?.name ?? '',
				priority,
				password,
				links: sendable.filter((l) => !l.file).map((l) => l.url),
				...(sendable.some((l) => l.by)
					? {
							clients: hands.filter((h) => !h.forwarder).map((h) => h.id),
							forwarder: hands.find((h) => h.forwarder)?.id,
							choose,
							files: attached
								.filter((f) => carrier(f.by))
								.map((f) => ({ name: f.name + extension(f.by), data: f.data }))
						}
					: {})
			});
			await goto(resolve('/(app)'));
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('shipment.failed');
		} finally {
			busy = false;
		}
	}

	// The line above the title: what the paste gave.
	const kicker = $derived(
		[
			t('shipment.detected', { n: items.length }),
			parsed.ignored ? t('shipment.ignored', { n: parsed.ignored }) : '',
			checking ? t('common.checking') : ''
		]
			.filter(Boolean)
			.join(' · ')
	);

	// The label preview in the scene: the shipment as it will leave, before it has a number.
	const now = new Date().toISOString();
	const previewPkg = $derived({
		id: 0,
		name: name || defaultName,
		dir: target,
		autoAisle: auto,
		priority,
		files: Array.from({ length: Math.max(1, count) }, (_, i) => ({ id: i + 1 }))
	} as unknown as PackageView);
	const landing = $derived(shipmentDir(previewPkg));
	const previewFile = $derived({
		id: 1,
		number: 'FR-····',
		name: count ? name || defaultName : t('shipment.empty'),
		url: '',
		subdir: '',
		size: totalSize > 0 ? totalSize : -1,
		received: 0,
		hoster: hosts[0] ?? '',
		createdAt: now,
		updatedAt: now
	} as unknown as FileView);

	// Cmd/Ctrl + Enter ships from the links field.
	const mac = typeof navigator !== 'undefined' && /mac/i.test(navigator.platform);
	function onKey(e: KeyboardEvent) {
		if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && count && !busy) {
			e.preventDefault();
			(e.currentTarget as HTMLElement).closest('form')?.requestSubmit();
		}
	}

	useScene(() => stage);
</script>

<svelte:head><title>{t('shipment.new')} · Fret</title></svelte:head>

{#snippet stage()}
	<ParcelScene
		file={previewFile}
		pkg={previewPkg}
		stamps={[
			{
				label: count ? t('shipment.ready') : t('shipment.empty'),
				sub: t('shipment.previewHead'),
				tone: count ? 'transit' : 'dock'
			}
		]}
		caption={t('shipment.preview')}
	>
		<dl class="sheet">
			<div>
				<dt>{t('label.carrier')}</dt>
				<dd>{hosts.length ? hosts.join(', ') : NONE}</dd>
			</div>
			<div>
				<dt>{t('label.totalWeight')}</dt>
				<dd>{totalSize > 0 ? bytes(totalSize) : NONE}</dd>
			</div>
			<div>
				<dt>{t('label.priority')}</dt>
				<dd>{priorityLabel(priority)}</dd>
			</div>
			<div>
				<dt>{t('common.password')}</dt>
				<dd>{password ? t('common.yes') : t('common.none')}</dd>
			</div>
		</dl>
		<div class="landing">
			{t('scene.willLand')}
			<span class="mono">{t('shipment.warehousePrefix')}{landing ? `${landing}/` : ''}</span>
		</div>
	</ParcelScene>
{/snippet}

<a class="crumb" href={resolve('/(app)')}>← {t('nav.dock')}</a>

<ScreenTitle
	{kicker}
	title={count ? t('shipment.titleHead', { n: count }) : `${t('shipment.new')}.`}
	muted={count ? t('shipment.titleTail') : undefined}
	subtitle={t('shipment.subtitle')}
/>

<form
	class="ship"
	onsubmit={ship}
	ondragover={onDrag}
	ondragleave={() => (dragging = false)}
	ondrop={onDrop}
>
	<section>
		<label class="caps head" for="links">{t('shipment.linksLabel')}</label>
		<!-- svelte-ignore a11y_autofocus -->
		<textarea
			id="links"
			class="input"
			class:dragging
			bind:value={text}
			onkeydown={onKey}
			autofocus
			spellcheck="false"
			placeholder="https://example.com/file.zip&#10;magnet:?xt=urn:btih:…"></textarea>
		<div class="add">
			<input
				class="sr-only"
				type="file"
				accept=".torrent,.nzb,application/x-bittorrent,application/x-nzb"
				multiple
				tabindex="-1"
				aria-hidden="true"
				bind:this={picker}
				onchange={(e) => attach(e.currentTarget.files)}
			/>
			<button class="btn btn-sm" type="button" onclick={() => picker?.click()}
				>{t('shipment.addTorrent')}</button
			>
			{#if dragging}<span class="hint">{t('shipment.dropTorrent')}</span>{/if}
		</div>

		{#if items.length}
			<div class="rows">
				{#each items as l (l.url)}
					{@const c = checks.get(l.url)}
					<div class="row" title={c?.note || l.url}>
						<span class="tag" aria-hidden="true"><i></i><i class="bars"></i></span>
						<span class="main">
							<span class="name">{c?.name || l.name}</span>
							<span class="mono sub"
								>{l.by
									? l.file
										? extension(l.by)
										: 'magnet'
									: carrierTitle(c?.hoster || l.host)}{c && c.size > 0
									? ` · ${bytes(c.size)}`
									: ''}</span
							>
						</span>
						<span class="state">
							{#if l.by && carrier(l.by)}
								<span class="mono wait"
									>{t('shipment.byClient', { name: carrier(l.by)!.name })}</span
								>
							{:else if l.by}
								<span class="ko"
									><ToneIcon tone="ko" />{t(
										l.by === 'usenet' ? 'shipment.noUsenet' : 'shipment.noClient'
									)}</span
								>
							{:else if !c}
								<span class="mono wait">{t('common.checking')}</span>
							{:else if c.online === 'online'}
								<span class="ok">
									<svg
										width="14"
										height="14"
										viewBox="0 0 24 24"
										fill="none"
										stroke="currentColor"
										stroke-width="2"
										stroke-linecap="round"
										stroke-linejoin="round"
										aria-hidden="true"><path d="M20 6 9 17l-5-5" /></svg
									>{t('shipment.online')}</span
								>
							{:else if c.online === 'offline'}
								<span class="ko">
									<svg
										width="14"
										height="14"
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
									>{t('shipment.offline')}</span
								>
							{:else}
								<span class="mono wait">{t('shipment.unknown')}</span>
							{/if}
						</span>
						{#if l.file}
							<button
								class="btn btn-sm btn-ghost out"
								type="button"
								aria-label={t('shipment.removeItem', { name: l.name })}
								title={t('shipment.removeItem', { name: l.name })}
								onclick={() => (attached = attached.filter((f) => f.key !== l.url))}
								><svg
									width="14"
									height="14"
									viewBox="0 0 24 24"
									fill="none"
									stroke="currentColor"
									stroke-width="1.8"
									stroke-linecap="round"
									aria-hidden="true"><path d="M6 6l12 12M18 6 6 18" /></svg
								></button
							>
						{/if}
					</div>
				{/each}
			</div>
		{/if}
		{#if able.torrent.length && has('torrent')}
			<label class="choose">
				<input type="checkbox" bind:checked={choose} aria-describedby="choose-hint" />
				<span
					>{t('shipment.choose')}<span class="hint" id="choose-hint"
						>{t('shipment.chooseHint')}</span
					></span
				>
			</label>
		{/if}
		{#if clients.loaded}
			{#each kinds.filter((k) => stranded.some((l) => l.by === k)) as kind (kind)}
				<div class="connect">
					<p>{t(kind === 'usenet' ? 'shipment.noUsenetHint' : 'shipment.noClientHint')}</p>
					<a class="btn btn-sm" href="{resolve('/(app)/carriers')}?client={kind}"
						>{t('shipment.connectClient')}</a
					>
				</div>
			{/each}
		{/if}
	</section>

	<section class="opts">
		<div class="field">
			<label for="name">{t('shipment.name')}</label>
			<input id="name" class="input" bind:value={name} maxlength="120" placeholder={defaultName} />
		</div>
		<div class="field">
			<label for={aisles.length ? 'aisle' : 'dir'}>{t('label.warehouse')}</label>
			{#if aisles.length}
				<select id="aisle" class="input" bind:value={place} aria-describedby="dir-hint">
					<option value="auto">{t('aisle.auto')}</option>
					{#each aisles as a, i (a.name)}
						<option value={i}>{a.name}</option>
					{/each}
					<option value="other">{t('aisle.other')}</option>
				</select>
			{/if}
			{#if place === 'other'}
				<div class="dir">
					<span class="mono">{t('shipment.warehousePrefix')}</span>
					<input
						id="dir"
						class="input"
						bind:value={dir}
						placeholder={t('shipment.dirPlaceholder')}
						aria-label={aisles.length ? t('aisle.dir') : undefined}
						aria-describedby="dir-hint"
					/>
				</div>
			{/if}
			<span class="hint" id="dir-hint"
				>{aisle
					? `${t('shipment.warehousePrefix')}${aisle.dir}/`
					: auto
						? t('aisle.autoHint')
						: t('shipment.dirHint')}</span
			>
		</div>
		{#each kinds.filter((k) => able[k].length > 1 && has(k)) as kind (kind)}
			<div class="field">
				<label for="client-{kind}"
					>{able[kind].some((h) => h.forwarder)
						? t('shipment.torrentsBy')
						: t(`client.kind.${kind}`)}</label
				>
				<select
					id="client-{kind}"
					class="input"
					value={key(carrier(kind)!)}
					onchange={(e) => (choice[kind] = e.currentTarget.value)}
				>
					{#each able[kind] as h (key(h))}
						<option value={key(h)}>{h.name}</option>
					{/each}
				</select>
			</div>
		{/each}
		<div class="field">
			<label for="password">{t('common.password')}</label>
			<input
				id="password"
				class="input"
				type="password"
				autocomplete="off"
				bind:value={password}
				placeholder={t('common.none')}
				aria-describedby="password-hint"
			/>
			<span class="hint" id="password-hint">{t('shipment.passwordHint')}</span>
		</div>
		<div class="field">
			<span class="caps" id="prio-label">{t('label.priority')}</span>
			<div class="prio" role="radiogroup" aria-labelledby="prio-label">
				{#each priorityIds as p (p)}
					<button
						class="btn btn-sm"
						type="button"
						role="radio"
						aria-checked={priority === p}
						onclick={() => (priority = p)}>{priorityLabel(p)}</button
					>
				{/each}
			</div>
			<span class="hint"
				>{t('priority.line', {
					label: priorityLabel(priority),
					hint: priorityHint(priority)
				})}</span
			>
		</div>
	</section>

	{#if error}<p class="alert" role="alert">{error}</p>{/if}

	<footer class="actions">
		<button class="btn btn-primary" type="submit" disabled={!count || busy}>
			{busy
				? t('shipment.shipping')
				: count
					? t('shipment.shipN', { n: count })
					: t('shipment.ship')}<kbd>{mac ? '⌘↵' : 'Ctrl ↵'}</kbd>
		</button>
		<a class="btn" href={resolve('/(app)')}>{t('common.cancel')}</a>
		{#if stranded.length && count}
			<span class="foot">{t('shipment.left', { n: stranded.length })}.</span>
		{/if}
		{#if offline.length}
			<span class="foot">{t('shipment.dropped', { n: offline.length })}.</span>
		{/if}
	</footer>
</form>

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
	.ship {
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 28px;
	}
	.head {
		display: block;
		margin-bottom: 10px;
	}
	textarea {
		min-height: 140px;
		resize: vertical;
		font-family: var(--font-mono);
		font-size: 13px;
		line-height: 20px;
	}
	textarea.dragging {
		border-color: var(--accent);
	}
	.add {
		margin-top: 10px;
		display: flex;
		align-items: center;
		gap: 12px;
	}
	.add .hint {
		font-size: 13px;
		color: var(--text-2);
	}
	.out {
		margin: 0 -8px 0 -6px;
		padding: 0 8px;
	}
	.choose {
		display: flex;
		gap: 12px;
		margin-top: 14px;
		padding: 0 14px;
		font-size: 15px;
		line-height: 20px;
		cursor: pointer;
	}
	.choose input {
		flex: none;
		width: 18px;
		height: 18px;
		margin: 1px 0 0;
		accent-color: var(--accent);
	}
	.choose .hint {
		display: block;
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
	}
	.connect {
		margin-top: 10px;
		padding: 0 14px;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px 24px;
		flex-wrap: wrap;
	}
	.connect p {
		flex: 1 1 300px;
		margin: 0;
		max-width: 56ch;
		font-size: 14px;
		line-height: 20px;
		color: var(--text-2);
	}
	.rows {
		margin-top: 10px;
		display: flex;
		flex-direction: column;
	}
	.row {
		display: flex;
		align-items: center;
		gap: 16px;
		padding: 8px 14px;
		border-radius: var(--r-key);
	}
	.tag {
		width: 26px;
		height: 34px;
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
		padding: 4px;
	}
	.tag i {
		display: block;
		height: 1.5px;
		background: var(--label-ink);
	}
	.tag .bars {
		height: 8px;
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
		font-size: 13px;
	}
	.ok,
	.ko {
		display: flex;
		align-items: center;
		gap: 6px;
		font-weight: 600;
	}
	.ok {
		color: var(--ok);
	}
	.ko {
		color: var(--err);
	}
	.wait {
		font-size: 12px;
		color: var(--text-3);
	}
	.opts {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 20px 24px;
	}
	.dir {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	.dir .mono {
		color: var(--text-2);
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
	/* The actions follow the form, as in S.O.K. */
	.actions {
		display: flex;
		align-items: center;
		gap: 12px;
		flex-wrap: wrap;
	}
	.foot {
		margin-left: auto;
		font-size: 13px;
		color: var(--text-2);
	}
	.landing {
		margin-top: 18px;
	}
	.sheet {
		margin-top: 20px;
	}
	@media (max-width: 760px) {
		.opts {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
