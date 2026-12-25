<script lang="ts">
	import { onMount, tick } from 'svelte';
	import {
		api,
		ApiError,
		type AccountView,
		type CarrierView,
		type CarriersResponse
	} from '#lib/api.ts';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';
	import { errorMessage } from '#lib/errors.ts';
	import { day, NONE } from '#lib/format.ts';
	import { t, type Key } from '#lib/i18n/index.svelte.ts';
	import CarrierPanel from '#lib/components/CarrierPanel.svelte';
	import ToneIcon from '#lib/components/ToneIcon.svelte';
	import { useScene } from '#lib/scene.svelte.ts';
	import { NO_FREE, noteCarriers, readyCount } from '#lib/carriers.svelte.ts';

	let data = $state<CarriersResponse | null>(null);
	let error = $state('');

	async function load() {
		try {
			data = await api.get<CarriersResponse>('/carriers');
			noteCarriers(data);
			error = '';
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		}
	}
	onMount(load);

	// What Fret knows of each service: where to find the key.
	// customs: its free mode imposes a wait between two parcels.
	type Brand = { help: Key; customs?: boolean };
	const brand: Record<string, Brand> = {
		alldebrid: { help: 'carrier.help.alldebrid' },
		realdebrid: { help: 'carrier.help.realdebrid' },
		debridlink: { help: 'carrier.help.debridlink' },
		premiumize: { help: 'carrier.help.premiumize' },
		torbox: { help: 'carrier.help.torbox' },
		linksnappy: { help: 'carrier.help.linksnappy' },
		megadebrid: { help: 'carrier.help.megadebrid' },
		debriditalia: { help: 'carrier.help.debriditalia' },
		get24: { help: 'carrier.help.get24' },
		highway: { help: 'carrier.help.highway' },
		'1fichier': { help: 'carrier.help.1fichier', customs: true },
		rapidgator: { help: 'carrier.help.rapidgator' },
		mega: { help: 'carrier.help.mega' },
		pixeldrain: { help: 'carrier.help.pixeldrain' },
		webshare: { help: 'carrier.help.webshare' }
	};
	const brandOf = (c: CarrierView) => {
		const b = brand[c.name];
		// Without an entry, a service that takes no account only has public links.
		const help = b?.help ?? (c.credentials === 'none' ? 'carrier.help.public' : null);
		return { help: help ? t(help) : '' };
	};

	const date = (iso: string | null) => (iso ? day(iso) : NONE);

	type Tone = 'ok' | 'ko' | 'dock' | 'customs' | 'notice';
	function accountStamp(a?: AccountView): { stamp: string; tone: Tone; sub: string } {
		const s = (id: string, tone: Tone) => ({
			stamp: t(`account.${id}.stamp` as Key),
			sub: t(`account.${id}.sub` as Key),
			tone
		});
		if (!a) return s('none', 'dock');
		if (!a.enabled) return s('disabled', 'dock');
		switch (a.status) {
			case 'ok':
				return s('ok', 'ok');
			case 'free':
				return s('free', 'notice');
			case 'expired':
				return s('expired', 'ko');
			case 'invalid':
				return s('invalid', 'ko');
			case 'error':
				return s('error', 'notice');
			default:
				return s('unknown', 'dock');
		}
	}

	const agreedDebrids = $derived(
		(data?.debrids ?? []).filter((d) => d.accounts.some((a) => a.enabled && a.status === 'ok'))
	);

	function debridFacts(d: CarrierView): [string, string][] {
		const a = d.accounts[0];
		const facts: [string, string][] = [];
		if (a) {
			if (a.expiresAt) facts.push([t('carrier.validUntil'), date(a.expiresAt)]);
			if (a.username) facts.push([t('carrier.account'), a.username]);
			if (a.detail) facts.push([t('carrier.info'), a.detail]);
			if (a.keyHint) facts.push([t('carrier.key'), a.keyHint]);
		} else {
			facts.push([t('carrier.role'), t('carrier.roleDebrid')]);
		}
		if (d.hosts) facts.push([t('carrier.hostsCovered'), String(d.hosts)]);
		return facts;
	}

	function hosterView(h: CarrierView) {
		const a = h.accounts[0];
		const st =
			h.credentials === 'none'
				? { stamp: t('carrier.public'), tone: 'ok' as Tone, sub: t('carrier.publicSub') }
				: accountStamp(a);
		if ((!a || st.tone !== 'ok') && agreedDebrids.length) {
			return { ...st, stamp: t('carrier.viaForwarder'), tone: 'customs' as Tone };
		}
		return st;
	}

	function hosterFacts(h: CarrierView): [string, string][] {
		const a = h.accounts[0];
		const premium = a?.enabled && a.status === 'ok';
		const facts: [string, string][] = [];
		if (premium) {
			if (a!.expiresAt) facts.push([t('carrier.validUntil'), date(a!.expiresAt)]);
			if (a!.username) facts.push([t('carrier.account'), a!.username]);
			facts.push([t('carrier.doors'), t('carrier.unlimited')]);
		} else if (agreedDebrids.length) {
			facts.push([t('label.forwarder'), agreedDebrids.map((d) => d.title).join(', ')]);
			facts.push([t('carrier.doors'), t('carrier.unlimited')]);
		} else if (NO_FREE.includes(h.name)) {
			facts.push([t('carrier.doors'), t('carrier.accountNeeded')]);
		} else {
			facts.push([
				t('carrier.doors'),
				h.freeSlots ? t('carrier.freeSlots', { n: h.freeSlots }) : t('carrier.unlimited')
			]);
			if (brand[h.name]?.customs) facts.push([t('carrier.customs'), t('carrier.customsHint')]);
		}
		if (h.folders) facts.push([t('carrier.folders'), t('carrier.foldersHint')]);
		facts.push([t('carrier.domains'), String(h.domains?.length ?? 0)]);
		return facts;
	}

	// The rows: forwarders, then carriers. The picked one is shown in the scene.
	type Row = {
		c: CarrierView;
		kind: 'debrid' | 'hoster';
		st: { stamp: string; tone: Tone; sub: string };
		facts: [string, string][];
	};
	const debridRows = $derived<Row[]>(
		(data?.debrids ?? []).map((c) => ({
			c,
			kind: 'debrid',
			st: accountStamp(c.accounts[0]),
			facts: debridFacts(c)
		}))
	);
	const hosterRows = $derived<Row[]>(
		(data?.hosters ?? []).map((c) => ({
			c,
			kind: 'hoster',
			st: hosterView(c),
			facts: hosterFacts(c)
		}))
	);
	let picked = $state<string | null>(null);
	// On a narrow window the scene follows the list, far below a row: bring it into view.
	async function pick(name: string) {
		picked = name;
		await tick();
		if (window.matchMedia('(max-width: 999px)').matches)
			document.querySelector('.scene')?.scrollIntoView();
	}
	const selected = $derived(
		picked === 'direct'
			? null
			: ([...debridRows, ...hosterRows].find((r) => r.c.name === picked) ??
					debridRows[0] ??
					hosterRows[0])
	);

	// Carriers that can deliver now (shared with the count of the navigation).
	const ready = $derived(data ? readyCount(data) : 0);
	const kicker = $derived(
		data ? t('carrier.kicker', { a: agreedDebrids.length, h: data.hosters.length }) : ''
	);

	// Direct links have no service of their own: the scene shows them with the same tag.
	const directCarrier = $derived({
		name: 'direct',
		title: t('carrier.direct'),
		credentials: 'none',
		accounts: [],
		domains: []
	} as unknown as CarrierView);

	useScene(() => (data ? stage : null));
</script>

<svelte:head><title>{t('nav.carriers')} · Fret</title></svelte:head>

{#snippet stage()}
	{#if selected}
		{#key selected.c.name}
			<CarrierPanel
				carrier={selected.c}
				kind={selected.kind}
				subtitle={selected.st.sub}
				stamp={selected.st.stamp}
				tone={selected.st.tone}
				facts={selected.facts}
				keyHelp={brandOf(selected.c).help}
				onchange={load}
			/>
		{/key}
	{:else}
		<CarrierPanel
			carrier={directCarrier}
			kind="hoster"
			subtitle={t('carrier.publicSub')}
			stamp={t('carrier.open')}
			tone="ok"
			facts={[]}
			keyHelp={t('carrier.directHint')}
			onchange={load}
		/>
	{/if}
{/snippet}

<ScreenTitle
	{kicker}
	title={t('carrier.titleHead', { n: ready })}
	muted={t('carrier.titleTail', { n: ready })}
	subtitle={t('carrier.subtitle')}
/>

{#if error}<p class="alert" role="alert">{error}</p>{/if}

{#if data}
	{#snippet list(rows: Row[])}
		{#each rows as r (r.c.name)}
			<button
				class="row"
				class:selected={selected?.c.name === r.c.name}
				type="button"
				aria-pressed={selected?.c.name === r.c.name}
				onclick={() => pick(r.c.name)}
			>
				<span class="main">
					<span class="name">{r.c.title}</span>
					<span class="sub">{r.st.sub}</span>
				</span>
				<span class="state tone-{r.st.tone}"><ToneIcon tone={r.st.tone} />{r.st.stamp}</span>
			</button>
		{/each}
	{/snippet}

	<section aria-labelledby="h-deb">
		<h2 class="caps head" id="h-deb">
			<span>{t('carrier.forwarders')}</span><span class="hint">{t('carrier.forwardersHint')}</span>
		</h2>
		{@render list(debridRows)}
	</section>

	<section aria-labelledby="h-car">
		<h2 class="caps head" id="h-car">
			<span>{t('nav.carriers')}</span><span class="mono">{data.hosters.length}</span>
		</h2>
		{@render list(hosterRows)}
		<button
			class="row"
			class:selected={picked === 'direct'}
			type="button"
			aria-pressed={picked === 'direct'}
			onclick={() => pick('direct')}
		>
			<span class="main">
				<span class="name">{t('carrier.direct')}</span>
				<span class="sub">{t('carrier.directHint')}</span>
			</span>
			<span class="state tone-ok"><ToneIcon tone="ok" />{t('carrier.open')}</span>
		</button>
	</section>
{/if}

<style>
	.head {
		margin: 0 0 6px;
		display: flex;
		justify-content: space-between;
		gap: 12px;
		padding: 0 14px 6px;
	}
	.head .hint {
		text-transform: none;
		letter-spacing: 0;
		font-weight: 400;
		font-size: 12px;
	}
	.head .mono {
		font-size: 11px;
		letter-spacing: 0;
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
	.main {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.name {
		font-size: 17px;
		line-height: 22px;
		font-weight: 600;
		letter-spacing: -0.02em;
	}
	.sub {
		font-size: 13px;
		line-height: 18px;
		color: var(--text-3);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.state {
		flex: none;
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 13px;
		font-weight: 600;
	}
	.tone-ok,
	.state.ok {
		color: var(--ok);
	}
	.tone-ko {
		color: var(--err);
	}
	.tone-dock {
		color: var(--text-3);
		font-weight: 500;
	}
	.tone-customs {
		color: var(--info);
	}
	.tone-notice {
		color: var(--warn);
	}
</style>
