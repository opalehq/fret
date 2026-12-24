<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError, type NotificationSettings, type NotificationTarget } from '#lib/api.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { i18n, languages, t } from '#lib/i18n/index.svelte.ts';
	import Line from './Line.svelte';

	// Edited locally, then saved together. A saved token is never shown again: its field stays empty,
	// and leaving it empty keeps the token.
	let { onsaved }: { onsaved: () => void } = $props();

	let saved = $state<NotificationSettings | null>(null); // as the server last answered
	let lang = $state('');
	let server = $state('');
	let topic = $state('');
	let ntfyToken = $state('');
	let url = $state('');
	let hookToken = $state('');
	let sokUrl = $state('');
	let sokKey = $state('');
	let forget = $state<Record<NotificationTarget, boolean>>({
		ntfy: false,
		webhook: false,
		sok: false
	});
	let busy = $state(false);
	let error = $state('');
	let testing = $state<NotificationTarget | null>(null);
	let results = $state<Partial<Record<NotificationTarget, { ok: boolean; text: string }>>>({});

	const dirty = $derived(
		saved !== null &&
			(lang !== saved.lang ||
				server.trim() !== saved.ntfy.server ||
				topic.trim() !== saved.ntfy.topic ||
				url.trim() !== saved.webhook.url ||
				ntfyToken !== '' ||
				hookToken !== '' ||
				sokUrl.trim() !== saved.sok.url ||
				sokKey !== '' ||
				forget.sok ||
				forget.ntfy ||
				forget.webhook)
	);
	const message = (err: unknown) =>
		err instanceof ApiError ? errorMessage(err) : t('error.generic');

	function show(s: NotificationSettings) {
		saved = s;
		lang = s.lang;
		server = s.ntfy.server;
		topic = s.ntfy.topic;
		url = s.webhook.url;
		sokUrl = s.sok.url;
		ntfyToken = hookToken = sokKey = '';
		forget = { ntfy: false, webhook: false, sok: false };
	}

	onMount(async () => {
		try {
			const s = await api.get<NotificationSettings>('/settings/notifications');
			show(s);
			// Nothing set up yet: the messages start in the language of the screen.
			if (!s.ntfy.topic && !s.webhook.url) saved = { ...s, lang: (lang = i18n.lang) };
		} catch (err) {
			error = message(err);
		}
	});

	// What a token becomes: a new one, removed, or left as it is.
	const token = (typed: string, target: NotificationTarget) =>
		typed.trim() || (forget[target] ? '' : null);

	// The server keeps a saved token for the same address only.
	const origin = (raw: string) => {
		try {
			return new URL(raw.trim()).origin;
		} catch {
			return raw.trim();
		}
	};
	const keepsNtfy = $derived(
		!!saved?.ntfy.hasToken &&
			!forget.ntfy &&
			origin(server || 'https://ntfy.sh') === origin(saved.ntfy.server)
	);
	const keepsHook = $derived(
		!!saved?.webhook.hasToken && !forget.webhook && origin(url) === origin(saved.webhook.url)
	);
	const keepsSok = $derived(
		!!saved?.sok.hasKey && !forget.sok && origin(sokUrl) === origin(saved.sok.url)
	);

	// What S.O.K answers, in words.
	function reason(code: string): string {
		if (code === 'wrong_key') return t('notify.sokWrongKey');
		if (code === 'auto_sort_off') return t('notify.sokSortOff');
		return t('notify.testFailed', { error: code });
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		results = {};
		try {
			show(
				await api.put<NotificationSettings>('/settings/notifications', {
					lang,
					ntfy: { server, topic, token: token(ntfyToken, 'ntfy') },
					webhook: { url, token: token(hookToken, 'webhook') },
					sok: { url: sokUrl, key: token(sokKey, 'sok') }
				})
			);
			onsaved();
		} catch (err) {
			error = message(err);
		} finally {
			busy = false;
		}
	}

	async function test(target: NotificationTarget) {
		testing = target;
		results[target] = undefined;
		try {
			const r = await api.post<{ received: boolean; error: string }>(
				'/settings/notifications/test',
				{ target }
			);
			results[target] = {
				ok: r.received,
				text: r.received ? t('notify.testOk') : reason(r.error)
			};
		} catch (err) {
			results[target] = { ok: false, text: message(err) };
		} finally {
			testing = null;
		}
	}
</script>

{#snippet testRow(target: NotificationTarget, on: boolean, keeps: boolean)}
	{#if on || keeps}
		<div class="row">
			{#if on}
				<button
					class="btn btn-sm"
					type="button"
					disabled={dirty || testing !== null}
					onclick={() => test(target)}>{t('notify.test')}</button
				>
			{/if}
			{#if keeps}
				<button class="btn btn-sm btn-ghost" type="button" onclick={() => (forget[target] = true)}
					>{t(target === 'sok' ? 'notify.sokRemoveKey' : 'notify.removeToken')}</button
				>
			{/if}
			{#if results[target]}
				<span class="result" class:ok={results[target]?.ok} role="status"
					>{results[target]?.text}</span
				>
			{/if}
		</div>
	{/if}
{/snippet}

<form onsubmit={save}>
	<p class="hint">{t('notify.hint')}</p>
	{#if saved}
		<fieldset disabled={busy}>
			<h3>ntfy</h3>
			<div class="grid">
				<div class="field">
					<label for="n-topic">{t('notify.topic')}</label>
					<input
						id="n-topic"
						class="input"
						maxlength="64"
						spellcheck="false"
						autocomplete="off"
						aria-describedby="n-topic-hint"
						bind:value={topic}
					/>
				</div>
				<div class="field">
					<label for="n-server">{t('notify.server')}</label>
					<input
						id="n-server"
						class="input"
						type="url"
						spellcheck="false"
						autocomplete="off"
						placeholder="https://ntfy.sh"
						bind:value={server}
					/>
				</div>
				<div class="field">
					<label for="n-token">{t('notify.token')}</label>
					<input
						id="n-token"
						class="input"
						type="password"
						autocomplete="off"
						placeholder={keepsNtfy ? t('notify.tokenSaved') : t('common.none')}
						bind:value={ntfyToken}
					/>
				</div>
			</div>
			<p class="hint" id="n-topic-hint">{t('notify.topicHint')}</p>
			{@render testRow('ntfy', saved.ntfy.topic !== '', keepsNtfy)}

			<h3>{t('notify.webhook')}</h3>
			<div class="grid hook">
				<div class="field">
					<label for="n-url">{t('notify.url')}</label>
					<input
						id="n-url"
						class="input"
						type="url"
						spellcheck="false"
						autocomplete="off"
						placeholder="https://example.com/fret"
						aria-describedby="n-url-hint"
						bind:value={url}
					/>
				</div>
				<div class="field">
					<label for="n-hook-token">{t('notify.token')}</label>
					<input
						id="n-hook-token"
						class="input"
						type="password"
						autocomplete="off"
						placeholder={keepsHook ? t('notify.tokenSaved') : t('common.none')}
						bind:value={hookToken}
					/>
				</div>
			</div>
			<p class="hint" id="n-url-hint">{t('notify.webhookHint')}</p>
			{@render testRow('webhook', saved.webhook.url !== '', keepsHook)}

			<h3>S.O.K Server</h3>
			<div class="grid hook">
				<div class="field">
					<label for="n-sok-url">{t('notify.url')}</label>
					<input
						id="n-sok-url"
						class="input"
						type="url"
						spellcheck="false"
						autocomplete="off"
						placeholder="http://sok:8080"
						aria-describedby="n-sok-hint"
						bind:value={sokUrl}
					/>
				</div>
				<div class="field">
					<label for="n-sok-key">{t('notify.sokKey')}</label>
					<input
						id="n-sok-key"
						class="input"
						type="password"
						autocomplete="off"
						placeholder={keepsSok ? t('notify.sokKeySaved') : ''}
						bind:value={sokKey}
					/>
				</div>
			</div>
			<p class="hint" id="n-sok-hint">{t('notify.sokHint')}</p>
			{@render testRow('sok', saved.sok.url !== '', keepsSok)}

			<div class="lang">
				<Line label={t('notify.lang')}>
					<select class="input" aria-label={t('notify.lang')} bind:value={lang}>
						{#each languages as l (l.value)}
							<option value={l.value} lang={l.value}>{l.label}</option>
						{/each}
					</select>
				</Line>
			</div>
		</fieldset>
		<div class="row">
			<button class="btn btn-sm btn-primary" type="submit" disabled={busy || !dirty}
				>{t('notify.save')}</button
			>
			{#if dirty}<span class="dirty">{t('settings.unsaved')}</span>{/if}
		</div>
	{/if}
	{#if error}<p class="alert" role="alert">{error}</p>{/if}
</form>

<style>
	fieldset {
		min-width: 0;
		margin: 0;
		padding: 0;
		border: 0;
	}
	h3 {
		margin: 14px 0 10px;
		font-size: 14px;
		font-weight: 600;
	}
	.hint {
		margin: 6px 0 10px;
		max-width: 600px;
		font-size: 13px;
		line-height: 1.5;
		color: var(--text-3);
	}
	.grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 12px 16px;
	}
	.hook {
		grid-template-columns: 2fr 1fr;
	}
	.input {
		min-width: 0;
		padding: 6px 10px;
		font-size: 13px;
	}
	.lang {
		margin-top: 16px;
	}
	.lang .input {
		width: auto;
	}
	.row {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 10px;
		margin-top: 6px;
	}
	.result {
		font-size: 13px;
		color: var(--err);
	}
	.result.ok {
		color: var(--ok);
	}
	.dirty {
		font-size: 13px;
		color: var(--warn);
	}
	form > .row {
		margin-top: 14px;
	}
	@media (max-width: 760px) {
		.grid,
		.hook {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
