<script lang="ts">
	import { torrentForwarders } from '#lib/carriers.svelte.ts';
	import { clients } from '#lib/clients.svelte.ts';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import {
		api,
		ApiError,
		type ApiToken,
		type CollectSettings,
		type CreatedToken,
		type Health,
		type QueueSettings,
		type ScheduleWindow,
		type UnpackSettings
	} from '#lib/api.ts';
	import { setAuthState } from '#lib/auth.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { dateTime, NONE, rateUnit } from '#lib/format.ts';
	import { i18n, languages, t, type Key, type Lang } from '#lib/i18n/index.svelte.ts';
	import { theme, type ThemeChoice } from '#lib/theme.svelte.ts';
	import ScreenTitle from '#lib/components/ScreenTitle.svelte';
	import Line from '#lib/components/settings/Line.svelte';
	import Choice from '#lib/components/settings/Choice.svelte';
	import Aisles from '#lib/components/settings/Aisles.svelte';
	import Notifications from '#lib/components/settings/Notifications.svelte';
	import Switch from '#lib/components/settings/Switch.svelte';
	import { useScene } from '#lib/scene.svelte.ts';
	import HoursWeek from '#lib/components/HoursWeek.svelte';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
	const protectedByPassword = $derived(data.auth.mode === 'password');
	const message = (err: unknown) =>
		err instanceof ApiError ? errorMessage(err) : t('error.generic');

	const themes: ThemeChoice[] = ['dark', 'light', 'auto'];

	let version = $state('');
	onMount(async () => {
		version = (await api.get<Health>('/health').catch(() => null))?.version ?? '';
		await loadTokens();
	});

	// ---------- The dock: gauge, doors, segments, open: each change applies at once ----------
	const MB = 1_000_000;
	let saved = $state<QueueSettings | null>(null); // as the server last answered
	let qError = $state('');
	let qStatus = $state(''); // "saved" message, per section

	onMount(async () => {
		try {
			saved = await api.get<QueueSettings>('/settings/queue');
			schedule = (saved.schedule ?? []).map(withMB);
		} catch (err) {
			qError = message(err);
		}
	});

	async function patchQueue(patch: Partial<QueueSettings>, where: string) {
		if (!saved) return;
		const before = saved;
		saved = { ...saved, ...patch }; // optimistic
		qError = '';
		try {
			// The hours being edited are not sent: they have their own save button.
			saved = await api.put<QueueSettings>('/settings/queue', {
				...before,
				...patch,
				schedule: before.schedule
			});
			flash(where);
		} catch (err) {
			saved = before;
			qError = message(err);
		}
	}

	let flashTimer: ReturnType<typeof setTimeout> | undefined;
	function flash(where: string) {
		qStatus = where;
		clearTimeout(flashTimer);
		flashTimer = setTimeout(() => (qStatus = ''), 2000);
	}

	// Gauge: presets in MB/s, 0 = no limit; any other value shows in the "other" tile.
	const presets = [20, 40, 80, 120];
	const gaugeMB = $derived(saved ? Math.round((saved.speedLimit / MB) * 10) / 10 : 0);
	const custom = $derived(saved !== null && gaugeMB !== 0 && !presets.includes(gaugeMB));
	let customMB = $state<number | null>(null);
	let editingCustom = $state(false);
	const setGauge = (mb: number) => patchQueue({ speedLimit: Math.round(mb * MB) }, 'gauge');
	function commitCustom(e: SubmitEvent) {
		e.preventDefault();
		if (customMB && customMB > 0) setGauge(customMB);
		editingCustom = false;
	}
	const gaugeLabel = $derived(gaugeMB ? `${gaugeMB} ${rateUnit()}` : t('band.unlimited'));

	// Doors: 1 to 12 shown (the server accepts up to 20: a larger value gets its own tile).
	const doorTiles = $derived.by(() => {
		const n = Array.from({ length: 12 }, (_, i) => i + 1);
		if (saved && saved.slots > 12) n.push(saved.slots);
		return n;
	});

	let segTimer: ReturnType<typeof setTimeout> | undefined;
	function stepSegments(delta: number) {
		if (!saved) return;
		const n = Math.min(16, Math.max(1, saved.segments + delta));
		if (n === saved.segments) return;
		saved = { ...saved, segments: n };
		clearTimeout(segTimer);
		segTimer = setTimeout(() => patchQueue({ segments: n }, 'doors'), 400);
	}

	// ---------- Warehouse: delay before a delivered shipment leaves the dock ----------
	const storeChoices = [0, 1, 6, 24, 72, 168];
	const storeOptions = $derived(
		saved && !storeChoices.includes(saved.storeAfter)
			? [...storeChoices, saved.storeAfter].sort((a, b) => a - b)
			: storeChoices
	);
	const storeLabel = (h: number) =>
		h === 0
			? t('settings.storeNever')
			: h % 24 === 0
				? t('settings.storeDays', { n: h / 24 })
				: t('settings.storeHours', { n: h });

	// ---------- Register cleanup: delay before a stored shipment is forgotten ----------
	const forgetChoices = [0, 30, 90, 365];
	const forgetOptions = $derived(
		saved && !forgetChoices.includes(saved.forgetAfter)
			? [...forgetChoices, saved.forgetAfter].sort((a, b) => a - b)
			: forgetChoices
	);
	const forgetLabel = (d: number) =>
		d === 0
			? t('settings.storeNever')
			: d % 365 === 0
				? t('settings.forgetYears', { n: d / 365 })
				: t('settings.storeDays', { n: d });
	function setForget(d: number) {
		if (!saved) return;
		// A shorter delay forgets shipments within the minute: ask first.
		const shorter = d > 0 && (saved.forgetAfter === 0 || d < saved.forgetAfter);
		if (shorter && !confirm(t('settings.forgetConfirm', { delay: forgetLabel(d) }))) return;
		patchQueue({ forgetAfter: d }, 'store');
	}

	// ---------- Dock hours: edited locally, previewed on the week, saved with a button ----------
	type EditWindow = ScheduleWindow & { speedMB: number };
	const withMB = (w: ScheduleWindow): EditWindow => ({
		...w,
		speedMB: Math.round((w.speedLimit / MB) * 10) / 10 || 2
	});
	let schedule = $state<EditWindow[]>([]);
	let hError = $state('');
	let hBusy = $state(false);

	const days = [1, 2, 3, 4, 5, 6, 7];
	const dayShort = (d: number) => t(`day.short.${d}` as Key);
	const dayLong = (d: number) => t(`day.long.${d}` as Key);
	const toWire = (w: EditWindow): ScheduleWindow => ({
		days: w.days,
		start: w.start,
		end: w.end,
		action: w.action,
		speedLimit: w.action === 'limit' ? Math.round((w.speedMB || 0) * MB) : 0
	});
	const preview = $derived(schedule.map(toWire));
	const hoursDirty = $derived(
		saved !== null && JSON.stringify(preview) !== JSON.stringify(saved.schedule ?? [])
	);

	function addWindow() {
		schedule.push({
			days: [1, 2, 3, 4, 5, 6, 7],
			start: '01:00',
			end: '07:00',
			action: 'night',
			speedLimit: 0,
			speedMB: 2
		});
	}
	function toggleDay(w: ScheduleWindow, d: number) {
		w.days = w.days.includes(d) ? w.days.filter((x) => x !== d) : [...w.days, d].sort();
	}

	async function saveHours(e: SubmitEvent) {
		e.preventDefault();
		if (!saved) return;
		hBusy = true;
		hError = '';
		try {
			saved = await api.put<QueueSettings>('/settings/queue', { ...saved, schedule: preview });
			schedule = (saved.schedule ?? []).map(withMB);
			flash('hours');
		} catch (err) {
			hError = message(err);
		} finally {
			hBusy = false;
		}
	}

	// ---------- Collection and unpacking: switches apply at once ----------
	let collect = $state<CollectSettings | null>(null);
	let unpackSet = $state<UnpackSettings | null>(null);
	let passwordsText = $state('');
	let pError = $state('');

	onMount(async () => {
		try {
			collect = await api.get<CollectSettings>('/settings/collect');
			unpackSet = await api.get<UnpackSettings>('/settings/unpack');
			passwordsText = unpackSet.passwords.join('\n');
		} catch (err) {
			pError = message(err);
		}
	});

	async function patchCollect(patch: Partial<CollectSettings>) {
		if (!collect) return;
		const before = collect;
		collect = { ...collect, ...patch };
		pError = '';
		try {
			collect = await api.put<CollectSettings>('/settings/collect', {
				enabled: collect.enabled,
				confirm: collect.confirm
			});
			flash('post');
		} catch (err) {
			collect = before;
			pError = message(err);
		}
	}

	async function patchUnpack(patch: Partial<UnpackSettings>) {
		if (!unpackSet) return;
		const before = unpackSet;
		unpackSet = { ...unpackSet, ...patch };
		pError = '';
		try {
			unpackSet = await api.put<UnpackSettings>('/settings/unpack', {
				auto: unpackSet.auto,
				deleteArchives: unpackSet.deleteArchives,
				passwords: unpackSet.passwords
			});
			passwordsText = unpackSet.passwords.join('\n');
			flash('post');
		} catch (err) {
			unpackSet = before;
			pError = message(err);
		}
	}
	const passwordsDirty = $derived(
		unpackSet !== null &&
			passwordsText
				.split('\n')
				.map((p) => p.trim())
				.filter(Boolean)
				.join('\n') !== unpackSet.passwords.join('\n')
	);
	function savePasswords(e: SubmitEvent) {
		e.preventDefault();
		patchUnpack({ passwords: passwordsText.split('\n') });
	}

	// ---------- Password ----------
	let current = $state('');
	let next = $state('');
	let pwError = $state('');
	let pwBusy = $state(false);

	async function changePassword(e: SubmitEvent) {
		e.preventDefault();
		pwBusy = true;
		pwError = '';
		try {
			await api.post('/auth/password', { current, next });
			// Every session is closed: back to the access screen.
			setAuthState(null);
			await goto(resolve('/(gate)/login'), { replaceState: true });
		} catch (err) {
			pwError = message(err);
		} finally {
			pwBusy = false;
		}
	}

	// ---------- API tokens ----------
	let tokens = $state<ApiToken[]>([]);
	let tokenName = $state('');
	let tokenError = $state('');
	let created = $state<CreatedToken | null>(null);
	let copied = $state(false);

	async function loadTokens() {
		try {
			tokens = (await api.get<{ tokens: ApiToken[] }>('/tokens')).tokens;
		} catch (err) {
			tokenError = message(err);
		}
	}

	async function createToken(e: SubmitEvent) {
		e.preventDefault();
		tokenError = '';
		copied = false;
		try {
			created = await api.post<CreatedToken>('/tokens', { name: tokenName });
			tokenName = '';
			await loadTokens();
		} catch (err) {
			tokenError = message(err);
		}
	}

	async function revoke(tok: ApiToken) {
		if (!confirm(t('tokens.revokeConfirm', { name: tok.name }))) return;
		try {
			await api.delete(`/tokens/${tok.id}`);
			if (created?.token.id === tok.id) created = null;
			await loadTokens();
		} catch (err) {
			tokenError = message(err);
		}
	}

	async function copySecret() {
		if (!created) return;
		try {
			await navigator.clipboard.writeText(created.secret);
			copied = true;
		} catch {
			copied = false;
		}
	}

	const when = (iso: string | null) => (iso ? dateTime(iso) : t('common.never'));

	// The gauge as words to choose: presets, no limit, and another value typed in.
	type GaugeChoice = number | 'other';
	const gaugeOptions = $derived([
		...presets.map((mb) => ({ value: mb as GaugeChoice, label: `${mb} ${rateUnit()}` })),
		{ value: 0 as GaugeChoice, label: t('settings.gaugeNone') },
		{
			value: 'other' as GaugeChoice,
			label: custom ? `${gaugeMB} ${rateUnit()}` : t('settings.gaugeOther')
		}
	]);
	const gaugeValue = $derived<GaugeChoice>(custom ? 'other' : gaugeMB);
	function chooseGauge(v: GaugeChoice) {
		if (v === 'other') {
			customMB = custom ? gaugeMB : null;
			editingCustom = true;
		} else {
			editingCustom = false;
			setGauge(v);
		}
	}

	useScene(() => stage);
</script>

<svelte:head><title>{t('nav.settings')} · Fret</title></svelte:head>

{#snippet stage()}
	<p class="caps scene-label">{t('settings.livePreview')} · {t('settings.schedule')}</p>
	<div class="week"><HoursWeek schedule={preview} {gaugeLabel} /></div>
	<p class="caps scene-label">{t('settings.yourAccess')}</p>
	<div class="avatar" aria-hidden="true">
		<svg
			viewBox="0 0 512 508"
			width="44"
			height="44"
			fill="none"
			stroke-width="40"
			stroke-linejoin="round"
			stroke-linecap="round"
			><path
				d="M124 121 256 62 442 146 256 229 70 146 70 360 256 446 442 360 442 146"
				stroke="var(--text)"
			/><path d="M256 284V446" stroke="var(--text)" /><path
				d="M168 106 349 188V356"
				stroke="var(--logo-tape)"
			/></svg
		>
	</div>
	<p class="scene-name display">Fret</p>
	<p class="scene-sub">
		{protectedByPassword ? t('common.password') : t('settings.accessNone')}
	</p>
	<div class="scene-lines">
		<Line label={t('settings.address')} value={location.host} />
		<Line label={t('settings.version')} value={version || NONE} />
	</div>
{/snippet}

{#snippet head(id: string, title: string, text: string, where: string)}
	<h2 {id}>
		{title}
		{#if qStatus === where && where}<span class="saved" role="status">{t('common.saved')}</span
			>{/if}
		{#if text}<small>{text}</small>{/if}
	</h2>
{/snippet}

{#snippet hint(text: string)}
	<p class="hint">{text}</p>
{/snippet}

<ScreenTitle title={t('nav.settings')} muted="." subtitle={t('settings.subtitle')} />

{#if qError}<p class="alert" role="alert">{qError}</p>{/if}

<div class="set">
	{#if saved}
		<!-- The dock -->
		<section aria-labelledby="s-dock">
			{@render head('s-dock', t('nav.dock'), t('settings.dockText'), 'doors')}
			<div>
				<Line label={t('settings.gaugeTitle')}>
					<Choice
						label={t('settings.gaugeTitle')}
						options={gaugeOptions}
						value={gaugeValue}
						onchoose={chooseGauge}
					/>
				</Line>
				{#if editingCustom}
					<form class="custom" onsubmit={commitCustom}>
						<label class="sr-only" for="g-custom">{t('settings.gaugeOther')} ({rateUnit()})</label>
						<!-- svelte-ignore a11y_autofocus -->
						<input
							id="g-custom"
							class="input"
							type="number"
							min="0.1"
							step="0.1"
							autofocus
							bind:value={customMB}
						/>
						<span class="mono">{rateUnit()}</span>
						<button class="btn btn-sm" type="submit">{t('common.save')}</button>
					</form>
				{/if}
				{@render hint(
					`${t('settings.gaugeSub')}${qStatus === 'gauge' ? ` · ${t('common.saved')}` : ''}.`
				)}
				<Line label={t('settings.doorsTitle')}>
					<Choice
						label={t('settings.doorsTitle')}
						mono
						options={doorTiles.map((n) => ({ value: n, label: String(n) }))}
						value={saved.slots}
						onchoose={(n) => patchQueue({ slots: n }, 'doors')}
					/>
				</Line>
				{@render hint(`${t('settings.doorsSub')}.`)}
				<Line label={t('settings.segments')} id="seg-l">
					<span class="stepper" role="group" aria-labelledby="seg-l">
						<button
							class="btn btn-sm"
							type="button"
							aria-label={t('settings.less')}
							disabled={saved.segments <= 1}
							onclick={() => stepSegments(-1)}>−</button
						>
						<output class="mono">{saved.segments}</output>
						<button
							class="btn btn-sm"
							type="button"
							aria-label={t('settings.more')}
							disabled={saved.segments >= 16}
							onclick={() => stepSegments(1)}>+</button
						>
					</span>
				</Line>
				{@render hint(t('settings.segmentsHint'))}
				<Switch
					label={t('settings.dockOpenRow')}
					checked={saved.open}
					onchange={(v) => patchQueue({ open: v }, 'doors')}
				/>
				{@render hint(saved.open ? t('settings.dockOpenHint') : t('settings.dockClosedHint'))}
				{#if torrentForwarders().length && clients.able('torrent').length}
					<Line label={t('settings.torrentsRow')}>
						<Choice
							label={t('settings.torrentsRow')}
							options={[
								{ value: 'forwarder' as const, label: t('label.forwarder') },
								{ value: 'client' as const, label: t('client.kind.torrent') }
							]}
							value={saved.torrentsBy}
							onchoose={(by) => patchQueue({ torrentsBy: by }, 'doors')}
						/>
					</Line>
					{@render hint(t('settings.torrentsHint'))}
				{/if}
			</div>
		</section>

		<!-- Dock hours -->
		<section aria-labelledby="s-hours">
			{@render head('s-hours', t('settings.schedule'), t('settings.hoursSub'), 'hours')}
			<form class="windows" onsubmit={saveHours}>
				{@render hint(t('settings.scheduleHint'))}
				{#each schedule as w, i (i)}
					<div class="window">
						<div class="days" role="group" aria-label={t('settings.days')}>
							{#each days as d (d)}
								<button
									type="button"
									aria-pressed={w.days.includes(d)}
									title={dayLong(d)}
									aria-label={dayLong(d)}
									onclick={() => toggleDay(w, d)}>{dayShort(d)}</button
								>
							{/each}
						</div>
						<div class="when">
							<label>
								<span class="sr-only">{t('settings.from')}</span>
								<input class="input" type="time" required bind:value={w.start} />
							</label>
							<span class="arrow" aria-hidden="true">→</span>
							<label>
								<span class="sr-only">{t('settings.to')}</span>
								<input class="input" type="time" required bind:value={w.end} />
							</label>
							<label>
								<span class="sr-only">{t('settings.action')}</span>
								<select class="input" bind:value={w.action}>
									<option value="night">{t('settings.action.night')}</option>
									<option value="limit">{t('settings.action.limit')}</option>
									<option value="close">{t('settings.action.close')}</option>
								</select>
							</label>
							{#if w.action === 'limit'}
								<label class="mb">
									<span class="sr-only">{t('settings.gaugeTitle')} ({rateUnit()})</span>
									<input class="input" type="number" min="0.1" step="0.1" bind:value={w.speedMB} />
									<span class="mono">{rateUnit()}</span>
								</label>
							{/if}
							<button
								class="btn btn-sm btn-danger"
								type="button"
								onclick={() => schedule.splice(i, 1)}>{t('common.delete')}</button
							>
						</div>
					</div>
				{/each}
				<div class="row">
					<button class="btn btn-sm" type="button" onclick={addWindow}
						>+ {t('settings.addWindow')}</button
					>
					<button class="btn btn-sm btn-primary" type="submit" disabled={hBusy || !hoursDirty}
						>{t('settings.saveHours')}</button
					>
					{#if hoursDirty}<span class="dirty">{t('settings.unsaved')}</span>{/if}
				</div>
				{#if hError}<p class="alert" role="alert">{hError}</p>{/if}
			</form>
		</section>

		<!-- Warehouse -->
		<section aria-labelledby="s-store">
			{@render head('s-store', t('nav.warehouse'), t('settings.storeSub'), 'store')}
			<div>
				<Line label={t('settings.storeRow')}>
					<Choice
						label={t('settings.storeRow')}
						options={storeOptions.map((h) => ({ value: h, label: storeLabel(h) }))}
						value={saved.storeAfter}
						onchoose={(h) => patchQueue({ storeAfter: h }, 'store')}
					/>
				</Line>
				{@render hint(saved.storeAfter ? t('settings.storeHint') : t('settings.storeHintNever'))}
				<Line label={t('settings.forgetRow')}>
					<Choice
						label={t('settings.forgetRow')}
						options={forgetOptions.map((d) => ({ value: d, label: forgetLabel(d) }))}
						value={saved.forgetAfter}
						onchoose={setForget}
					/>
				</Line>
				{@render hint(saved.forgetAfter ? t('settings.forgetHint') : t('settings.forgetHintNever'))}
			</div>
		</section>
	{/if}

	<!-- Aisles -->
	<section aria-labelledby="s-aisles">
		{@render head('s-aisles', t('aisle.title'), t('aisle.sub'), 'aisles')}
		<Aisles onsaved={() => flash('aisles')} />
	</section>

	<!-- Collection and unpacking -->
	{#if collect && unpackSet}
		<section aria-labelledby="s-post">
			{@render head('s-post', t('settings.collectUnpack'), '', 'post')}
			<div>
				<Switch
					label={t('settings.collect')}
					checked={collect.enabled}
					onchange={(v) => patchCollect({ enabled: v })}
				/>
				{@render hint(
					collect.addr
						? t('settings.collectListening', { addr: collect.addr })
						: t('settings.collectOff')
				)}
				<Switch
					label={t('settings.collectConfirmRow')}
					checked={collect.confirm}
					disabled={!collect.enabled}
					onchange={(v) => patchCollect({ confirm: v })}
				/>
				{@render hint(t('settings.collectWarning'))}
				<Switch
					label={t('settings.unpackAutoRow')}
					checked={unpackSet.auto}
					onchange={(v) => patchUnpack({ auto: v })}
				/>
				{@render hint(t('settings.unpackAutoHint'))}
				<Switch
					label={t('settings.unpackDeleteRow')}
					checked={unpackSet.deleteArchives}
					onchange={(v) => patchUnpack({ deleteArchives: v })}
				/>
				{@render hint(t('settings.unpackDeleteHint'))}
				<form class="passwords" onsubmit={savePasswords}>
					<label class="caps" for="pw-list">{t('settings.passwords')}</label>
					<textarea
						id="pw-list"
						class="input"
						rows="3"
						spellcheck="false"
						bind:value={passwordsText}
						placeholder={t('settings.passwordsPlaceholder')}></textarea>
					{@render hint(t('settings.passwordsHint'))}
					<div>
						<button class="btn btn-sm" type="submit" disabled={!passwordsDirty}
							>{t('common.save')}</button
						>
					</div>
				</form>
				{#if pError}<p class="alert" role="alert">{pError}</p>{/if}
			</div>
		</section>
	{/if}

	<!-- Notifications -->
	<section aria-labelledby="s-notify">
		{@render head('s-notify', t('notify.title'), t('notify.sub'), 'notify')}
		<Notifications onsaved={() => flash('notify')} />
	</section>

	<!-- Appearance -->
	<section aria-labelledby="s-theme">
		{@render head('s-theme', t('settings.appearance'), t('settings.appearanceSub'), '')}
		<div>
			<Line label={t('settings.theme')}>
				<Choice
					label={t('settings.theme')}
					options={themes.map((th) => ({ value: th, label: t(`theme.${th}` as Key) }))}
					value={theme.choice}
					onchoose={(th) => theme.set(th)}
				/>
			</Line>
			{@render hint(t(`theme.${theme.choice}.hint` as Key))}
			<Line label={t('settings.language')}>
				<select
					class="lang"
					value={i18n.lang}
					onchange={(e) => i18n.set(e.currentTarget.value as Lang)}
					aria-label={t('settings.language')}
				>
					{#each languages as l (l.value)}
						<option value={l.value} lang={l.value}>{l.label}</option>
					{/each}
				</select>
			</Line>
		</div>
	</section>

	<!-- Access -->
	<section aria-labelledby="s-access">
		{@render head('s-access', t('settings.access'), '', '')}
		<div>
			{#if protectedByPassword}
				<form class="pw" onsubmit={changePassword}>
					<div class="field">
						<label for="pw-current">{t('settings.currentPassword')}</label>
						<input
							id="pw-current"
							class="input"
							type="password"
							autocomplete="current-password"
							required
							bind:value={current}
						/>
					</div>
					<div class="field">
						<label for="pw-next">{t('settings.newPassword')}</label>
						<input
							id="pw-next"
							class="input"
							type="password"
							autocomplete="new-password"
							minlength="8"
							required
							bind:value={next}
						/>
						<span class="hint">{t('settings.newPasswordHint')}</span>
					</div>
					<div>
						<button class="btn btn-sm" type="submit" disabled={pwBusy || !current || !next}>
							{t('settings.changePassword')}
						</button>
					</div>
				</form>
				{#if pwError}<p class="alert" role="alert">{pwError}</p>{/if}
			{:else}
				{@render hint(t('settings.authDisabled'))}
			{/if}
		</div>
	</section>

	<!-- API tokens -->
	<section aria-labelledby="s-tokens">
		{@render head('s-tokens', t('tokens.title'), '', '')}
		<div>
			<p class="hint">
				{t('tokens.hint')} <code class="mono">Authorization: Bearer &lt;token&gt;</code>
			</p>
			<form class="inline" onsubmit={createToken}>
				<label class="sr-only" for="token-name">{t('tokens.name')}</label>
				<input
					id="token-name"
					class="input"
					maxlength="60"
					placeholder={t('tokens.namePlaceholder')}
					bind:value={tokenName}
				/>
				<button class="btn btn-sm" type="submit" disabled={!tokenName.trim()}
					>{t('tokens.create')}</button
				>
			</form>

			{#if created}
				<div class="secret" role="status">
					<p>{t('tokens.created', { name: created.token.name })}</p>
					<div class="secret-row">
						<code class="mono">{created.secret}</code>
						<button class="btn btn-sm" type="button" onclick={copySecret}>
							{copied ? t('tokens.copied') : t('tokens.copy')}
						</button>
					</div>
				</div>
			{/if}

			{#if tokenError}<p class="alert" role="alert">{tokenError}</p>{/if}

			{#each tokens as tok (tok.id)}
				<div class="token">
					<Line
						label={tok.name}
						value={`${tok.prefix}… · ${t('tokens.lastUsed')} ${when(tok.lastUsedAt)}`}
					/>
					<button class="btn btn-sm btn-ghost" type="button" onclick={() => revoke(tok)}>
						{t('tokens.revoke')}
					</button>
				</div>
			{:else}
				{@render hint(t('tokens.none'))}
			{/each}
		</div>
	</section>
</div>

<style>
	.set {
		max-width: 920px;
		padding-bottom: 32px;
	}
	/* A section: its name and a short text at the left, its lines at the right. */
	section {
		display: grid;
		grid-template-columns: 200px minmax(0, 1fr);
		gap: 0 24px;
		padding: 24px 0;
		border-top: 1px solid var(--line);
	}
	h2 {
		margin: 0;
		font-size: 18px;
		line-height: 24px;
		font-weight: 650;
		letter-spacing: -0.025em;
	}
	h2 small {
		display: block;
		max-width: 180px;
		margin-top: 6px;
		font-size: 13px;
		line-height: 1.45;
		font-weight: 400;
		letter-spacing: 0;
		color: var(--text-3);
	}
	.saved {
		margin-left: 8px;
		font-size: 12px;
		font-weight: 500;
		letter-spacing: 0;
		color: var(--ok);
	}
	.hint {
		margin: 2px 0 10px;
		max-width: 600px;
		font-size: 13px;
		line-height: 1.5;
		color: var(--text-3);
	}
	.hint code {
		font-size: 12px;
		color: var(--text-2);
	}
	.custom,
	.inline {
		display: flex;
		align-items: center;
		gap: 8px;
		margin: 4px 0 6px;
	}
	.custom .input {
		width: 120px;
	}
	.inline .input {
		flex: 1;
	}
	.stepper {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.stepper output {
		min-width: 20px;
		text-align: center;
		color: var(--text);
	}
	.lang {
		appearance: none;
		border: 0;
		background: transparent;
		padding-right: 14px;
		font: 13.5px var(--font-body);
		color: var(--text);
		text-align: right;
		cursor: pointer;
		background:
			linear-gradient(45deg, transparent 50%, currentColor 50%) right 4px center / 5px 5px no-repeat,
			linear-gradient(-45deg, transparent 50%, currentColor 50%) right 0 center / 5px 5px no-repeat;
	}
	.windows {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.window {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 12px 0;
		border-bottom: 1px solid var(--line);
	}
	.days {
		display: flex;
		gap: 12px;
	}
	.days button {
		border: 0;
		background: none;
		padding: 0;
		font: 13.5px var(--font-body);
		color: var(--text-3);
		cursor: pointer;
	}
	.days button[aria-pressed='true'] {
		color: var(--text);
		font-weight: 600;
	}
	.when {
		display: flex;
		align-items: center;
		gap: 8px;
		flex-wrap: wrap;
	}
	.when .input {
		width: auto;
		padding: 6px 10px;
		font-size: 13px;
	}
	.when .mb {
		display: flex;
		align-items: center;
		gap: 6px;
	}
	.when .mb .input {
		width: 80px;
	}
	.arrow {
		color: var(--text-3);
	}
	.row {
		display: flex;
		align-items: center;
		gap: 10px;
		margin-top: 6px;
	}
	.dirty {
		font-size: 13px;
		color: var(--warn);
	}
	.passwords {
		margin-top: 12px;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.passwords textarea {
		font-family: var(--font-mono);
		font-size: 13px;
	}
	.pw {
		display: flex;
		flex-direction: column;
		gap: 14px;
		max-width: 420px;
	}
	.secret {
		margin: 8px 0;
		padding: 12px 14px;
		border-radius: var(--r-key);
		background: var(--accent-soft);
		font-size: 13px;
	}
	.secret p {
		margin: 0 0 8px;
	}
	.secret-row {
		display: flex;
		align-items: center;
		gap: 10px;
	}
	.secret code {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.token {
		display: flex;
		align-items: center;
		gap: 12px;
	}
	.token > :global(:first-child) {
		flex: 1;
		min-width: 0;
	}
	/* Scene */
	.scene-label {
		align-self: stretch;
		margin: 0 0 18px;
	}
	.scene-label + .avatar {
		margin-top: 4px;
	}
	.week {
		align-self: stretch;
		margin-bottom: 36px;
	}
	.avatar {
		width: 96px;
		height: 96px;
		border-radius: 999px;
		display: grid;
		place-items: center;
		background: linear-gradient(165deg, var(--key), var(--surface));
		box-shadow:
			inset 0 0 0 1px var(--line-2),
			0 30px 60px var(--label-shadow);
	}
	.scene-name {
		margin: 22px 0 0;
		font-size: 30px;
		line-height: 1.1;
	}
	.scene-sub {
		margin: 6px 0 0;
		font-size: 14px;
		color: var(--text-2);
	}
	.scene-lines {
		align-self: stretch;
		margin-top: 22px;
	}
	@media (max-width: 700px) {
		section {
			grid-template-columns: minmax(0, 1fr);
			gap: 12px;
			padding: 18px 0;
		}
	}
</style>
