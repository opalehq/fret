<script lang="ts">
	import { resolve } from '$app/paths';
	import {
		api,
		ApiError,
		type ClientMapping,
		type ClientView,
		type DownloadsResponse,
		type DriverView
	} from '#lib/api.ts';
	import { clientName, clients } from '#lib/clients.svelte.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { dateTime, NONE } from '#lib/format.ts';
	import { i18n, t, type Key } from '#lib/i18n/index.svelte.ts';
	import ServiceTag from './ServiceTag.svelte';

	// A torrent or usenet client in the scene: its paper tag stamped with its state, what Fret knows
	// of it, its connection and actions. Without a client yet, the form to connect the program.
	let {
		client,
		driver,
		stamp,
		tone
	}: {
		client?: ClientView;
		driver: DriverView;
		stamp: string;
		tone: 'ok' | 'ko' | 'dock' | 'notice';
	} = $props();

	const name = $derived(client ? clientName(client) : driver.title);
	const role = $derived(t(`client.kind.${driver.kind}` as Key));
	const help = $derived.by(() => {
		const key = `client.help.${driver.name}`;
		return i18n.has(key) ? t(key) : '';
	});

	const ports: Record<string, number> = { transmission: 9091, nzbget: 6789 };
	// SABnzbd only has a key, qBittorrent takes one instead of a password.
	const keyOnly = $derived(driver.name === 'sabnzbd');
	const keyToo = $derived(driver.name === 'qbittorrent');

	let editing = $state(false);
	let url = $state('');
	let login = $state('');
	let secret = $state('');
	let mappings = $state<ClientMapping[]>([]);
	let busy = $state(false);
	let error = $state('');

	// How many downloads it holds, read once: the page of the client follows them live.
	let held = $state<number | null>(null);
	const id = $derived(client?.id);
	const connected = $derived(client?.enabled && client.status === 'ok');
	$effect(() => {
		held = null;
		if (!id || !connected) return;
		let current = true;
		api
			.get<DownloadsResponse>(`/clients/${id}/downloads`)
			.then((r) => {
				if (current && r.readAt) held = r.downloads.length;
			})
			.catch(() => {});
		return () => (current = false);
	});

	function edit() {
		url = client?.url ?? '';
		login = client?.login ?? '';
		secret = '';
		mappings = (client?.mappings ?? []).map((m) => ({ ...m }));
		error = '';
		editing = true;
	}

	// The saved password never goes to an address it was not typed for.
	const moved = $derived(
		!!client?.hasSecret && url.trim().replace(/\/+$/, '') !== client.url && !secret
	);
	const ready = $derived(!!url.trim() && !moved);

	async function run(fn: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await fn();
			editing = false;
			await clients.load();
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			busy = false;
		}
	}

	function save(e: SubmitEvent) {
		e.preventDefault();
		if (!ready) return;
		const body: Record<string, unknown> = {
			url: url.trim(),
			login: login.trim(),
			mappings: mappings.filter((m) => m.client.trim() && m.local.trim())
		};
		if (secret) body.secret = secret;
		void run(() =>
			client
				? api.patch(`/clients/${client.id}`, body)
				: api.post('/clients', { driver: driver.name, ...body })
		);
	}
	const check = () => run(() => api.post(`/clients/${client!.id}/check`));
	const toggle = () =>
		run(() => api.patch(`/clients/${client!.id}`, { enabled: !client!.enabled }));
	function remove() {
		if (!client || !confirm(t('client.removeConfirm', { name }))) return;
		void run(() => api.delete(`/clients/${client.id}`));
	}
</script>

<ServiceTag
	title={name}
	role={t('tag.client')}
	detail={role}
	bandLabel={t('tag.address')}
	bandValue={client ? client.url.replace(/^https?:\/\//, '') : NONE}
	{stamp}
	{tone}
	sub={client?.checkedAt ? dateTime(client.checkedAt) : role}
/>
<h2 class="display name">{name}</h2>
<p class="sub">{role}</p>

{#if client && !editing}
	<dl class="sheet wrap">
		{#if client.version}
			<div>
				<dt>{t('client.version')}</dt>
				<dd>{client.version}</dd>
			</div>
		{/if}
		{#if held !== null}
			<div>
				<dt>{t('client.holds')}</dt>
				<dd>{held}</dd>
			</div>
		{/if}
		{#if client.login}
			<div>
				<dt>{t('client.login')}</dt>
				<dd>{client.login}</dd>
			</div>
		{/if}
		{#each client.mappings as m (m.client)}
			<div>
				<dt class="mono">{m.client}</dt>
				<dd>{m.local}</dd>
			</div>
		{:else}
			<div>
				<dt>{t('client.folders')}</dt>
				<dd>{t('client.foldersSame')}</dd>
			</div>
		{/each}
	</dl>
	{#if client.error && client.status !== 'ok'}<p class="err">{client.error}</p>{/if}
	<div class="actions">
		{#if client.enabled}
			<a
				class="btn btn-sm btn-primary"
				href={resolve('/(app)/clients/[id]', { id: String(client.id) })}>{t('client.see')}</a
			>
		{/if}
		<button class="btn btn-sm" type="button" onclick={check} disabled={busy}>
			{busy ? t('common.checking') : t('carrier.test')}
		</button>
		<button class="btn btn-sm" type="button" onclick={edit} disabled={busy}
			>{t('client.edit')}</button
		>
		<button class="btn btn-sm" type="button" onclick={toggle} disabled={busy}>
			{client.enabled ? t('carrier.disable') : t('carrier.enable')}
		</button>
		<button class="btn btn-sm btn-danger" type="button" onclick={remove} disabled={busy}>
			{t('carrier.remove')}
		</button>
	</div>
{:else}
	<form onsubmit={save}>
		<div class="field">
			<label for="client-url">{t('client.address')}</label>
			<input
				id="client-url"
				class="input mono"
				type="url"
				inputmode="url"
				spellcheck="false"
				autocomplete="off"
				placeholder="http://192.168.1.10:{ports[driver.name] ?? 8080}"
				bind:value={url}
			/>
		</div>
		{#if !keyOnly}<div class="field">
				<label for="client-login">{t('client.login')}</label>
				<input
					id="client-login"
					class="input mono"
					spellcheck="false"
					autocomplete="off"
					autocapitalize="none"
					aria-describedby={keyToo ? 'client-login-hint' : undefined}
					bind:value={login}
				/>
				{#if keyToo}<span class="hint" id="client-login-hint">{t('client.loginHint')}</span>{/if}
			</div>{/if}
		<div class="field">
			<label for="client-secret"
				>{t(keyOnly ? 'client.key' : keyToo ? 'client.secret' : 'common.password')}</label
			>
			<input
				id="client-secret"
				class="input mono"
				type="password"
				autocomplete="off"
				placeholder={client?.hasSecret && !moved ? t('client.secretSaved') : ''}
				bind:value={secret}
			/>
			{#if moved}<span class="hint">{t(keyOnly ? 'client.keyAgain' : 'client.secretAgain')}</span
				>{/if}
		</div>

		<fieldset>
			<legend class="caps">{t('client.mappings')}</legend>
			<p class="hint">{t('client.mappingsHint', { name: driver.title })}</p>
			{#each mappings as m, i (i)}
				<div class="map">
					<input
						class="input mono"
						spellcheck="false"
						aria-label={t('client.mapClient', { name: driver.title })}
						placeholder="{t('client.mapClient', { name: driver.title })} : /downloads"
						bind:value={m.client}
					/>
					<input
						class="input mono"
						spellcheck="false"
						aria-label={t('client.mapLocal')}
						placeholder="{t('client.mapLocal')} : /data/downloads"
						bind:value={m.local}
					/>
					<button
						class="btn btn-sm btn-ghost"
						type="button"
						aria-label={t('client.removeMapping')}
						title={t('client.removeMapping')}
						onclick={() => mappings.splice(i, 1)}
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
				</div>
			{/each}
			<button
				class="btn btn-sm"
				type="button"
				onclick={() => mappings.push({ client: '', local: '' })}>{t('client.addMapping')}</button
			>
		</fieldset>

		<div class="actions">
			<button class="btn btn-sm btn-primary" type="submit" disabled={busy || !ready}>
				{busy ? t('common.checking') : client ? t('common.save') : t('client.connect')}
			</button>
			{#if client}
				<button class="btn btn-sm" type="button" onclick={() => (editing = false)}
					>{t('common.cancel')}</button
				>
			{/if}
		</div>
	</form>
	{#if help}<p class="help">{help}</p>{/if}
{/if}
{#if error}<p class="err" role="alert">{error}</p>{/if}

<style>
	.name {
		margin: 22px 0 0;
		font-size: 30px;
		line-height: 34px;
		text-align: center;
		overflow-wrap: anywhere;
	}
	.sub {
		margin: 4px 0 22px;
		font-size: 15px;
		color: var(--text-2);
		text-align: center;
	}
	form {
		width: 100%;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}
	.input.mono {
		font-family: var(--font-mono);
		font-size: 13px;
	}
	fieldset {
		margin: 0;
		padding: 0;
		border: 0;
		min-width: 0;
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 8px;
	}
	legend {
		padding: 0;
		margin-bottom: 6px;
	}
	.hint,
	.help {
		margin: 0;
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
	}
	.help {
		margin-top: 16px;
		width: 100%;
	}
	.map {
		width: 100%;
		display: grid;
		grid-template-columns: 1fr 1fr auto;
		gap: 6px;
		align-items: center;
	}
	.actions {
		margin-top: 22px;
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		justify-content: center;
	}
	form .actions {
		margin-top: 4px;
	}
	.err {
		margin: 16px 0 0;
		width: 100%;
		font-size: 13px;
		color: var(--err);
		overflow-wrap: anywhere;
	}
	@media (max-width: 699px) {
		.input.mono {
			font-size: 16px;
		}
		.map {
			grid-template-columns: 1fr auto;
		}
		.map .input:first-child {
			grid-column: 1 / -1;
		}
	}
</style>
