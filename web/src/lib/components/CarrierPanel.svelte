<script lang="ts">
	import type { Snippet } from 'svelte';
	import { api, ApiError, type AccountView, type CarrierView } from '#lib/api.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { t } from '#lib/i18n/index.svelte.ts';
	import ServiceTag from './ServiceTag.svelte';
	import { dateTime } from '#lib/format.ts';

	// A carrier or forwarder in the scene: its paper tag (name, domains, account) stamped with
	// its state, then its facts, its account and actions.
	let {
		carrier,
		kind,
		subtitle,
		stamp,
		tone,
		facts,
		keyHelp,
		onchange,
		children
	}: {
		carrier: CarrierView;
		kind: 'debrid' | 'hoster';
		subtitle: string;
		stamp: string;
		tone: 'ok' | 'ko' | 'dock' | 'customs' | 'notice';
		facts: [string, string][];
		keyHelp: string;
		onchange: () => void;
		children?: Snippet;
	} = $props();

	// One account per service in the UI (the API accepts several).
	const account = $derived<AccountView | undefined>(carrier.accounts[0]);
	// Services that ask for a user name, and what goes with it (password or premium key).
	const withLogin = $derived(
		carrier.credentials === 'login_password' || carrier.credentials === 'login_key'
	);
	const secretLabel = $derived(
		carrier.credentials === 'login_password'
			? t('carrier.password')
			: carrier.credentials === 'login_key'
				? t('carrier.premiumKey')
				: t('carrier.apiKey')
	);

	let editing = $state(false);
	let key = $state('');
	let login = $state('');
	let busy = $state(false);
	let error = $state('');

	async function run(fn: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await fn();
			editing = false;
			key = '';
			login = '';
			onchange();
		} catch (err) {
			error = err instanceof ApiError ? errorMessage(err) : t('error.generic');
		} finally {
			busy = false;
		}
	}

	function save(e: SubmitEvent) {
		e.preventDefault();
		if (!ready) return;
		const body: Record<string, string> = { apiKey: key };
		if (withLogin) body.login = login.trim() || account?.login || '';
		run(() =>
			account
				? api.patch(`/accounts/${account.id}`, body)
				: api.post('/accounts', { plugin: carrier.name, ...body })
		);
	}
	// A user name is needed for a new account; when replacing, the saved one is kept if left empty.
	const ready = $derived(!!key.trim() && (!withLogin || !!login.trim() || !!account?.login));
	const check = () => run(() => api.post(`/accounts/${account!.id}/check`));
	const toggle = () =>
		run(() => api.patch(`/accounts/${account!.id}`, { enabled: !account!.enabled }));
	function remove() {
		if (!account) return;
		if (!confirm(t('carrier.removeConfirm', { name: carrier.title }))) return;
		run(() => api.delete(`/accounts/${account.id}`));
	}
	const domains = $derived.by(() => {
		const list = carrier.domains ?? [];
		return list.length > 3
			? `${list.slice(0, 3).join(' · ')} +${list.length - 3}`
			: list.join(' · ');
	});
	const accountName = $derived(
		account
			? account.username || account.label || account.keyHint || t('carrier.account')
			: t('common.none')
	);
</script>

<ServiceTag
	title={carrier.title}
	role={kind === 'debrid' ? t('tag.forwarder') : t('tag.carrier')}
	detail={domains}
	bandLabel={t('tag.account')}
	bandValue={accountName}
	{stamp}
	{tone}
	sub={account?.checkedAt ? dateTime(account.checkedAt) : subtitle}
/>
<h2 class="display name" id="car-{carrier.name}">{carrier.title}</h2>
<p class="sub">{subtitle}</p>

<dl class="sheet wrap">
	{#each facts as [k, v] (k)}
		<div>
			<dt>{k}</dt>
			<dd title={v}>{v}</dd>
		</div>
	{/each}
</dl>

{#if account?.error && account.status !== 'ok'}
	<p class="err">{account.error}</p>
{/if}
{@render children?.()}

{#if carrier.credentials === 'none'}
	<p class="help">{keyHelp}</p>
{:else if editing || !account}
	<form class="key" onsubmit={save}>
		{#if withLogin}
			<label class="sr-only" for="login-{carrier.name}">{t('carrier.login')} {carrier.title}</label>
			<input
				id="login-{carrier.name}"
				class="input"
				type="text"
				autocomplete="username"
				spellcheck="false"
				placeholder={account?.login || t('carrier.login')}
				bind:value={login}
			/>
		{/if}
		<label class="sr-only" for="key-{carrier.name}">{secretLabel} {carrier.title}</label>
		<input
			id="key-{carrier.name}"
			class="input"
			type="password"
			autocomplete={carrier.credentials === 'login_password' ? 'current-password' : 'off'}
			spellcheck="false"
			placeholder={account && !withLogin ? t('carrier.newApiKey') : secretLabel}
			bind:value={key}
		/>
		<div class="actions">
			<button class="btn btn-sm btn-primary" type="submit" disabled={busy || !ready}>
				{busy ? t('common.checking') : account ? t('carrier.replace') : t('carrier.add')}
			</button>
			{#if account}
				<button class="btn btn-sm" type="button" onclick={() => (editing = false)}
					>{t('common.cancel')}</button
				>
			{/if}
		</div>
	</form>
	<p class="help">{keyHelp}</p>
{:else}
	<div class="actions">
		<button class="btn btn-sm" type="button" onclick={check} disabled={busy}>
			{busy ? t('common.checking') : t('carrier.test')}
		</button>
		<button class="btn btn-sm" type="button" onclick={() => (editing = true)} disabled={busy}>
			{withLogin ? t('carrier.changeLogin') : t('carrier.changeKey')}
		</button>
		<button class="btn btn-sm" type="button" onclick={toggle} disabled={busy}>
			{account.enabled ? t('carrier.disable') : t('carrier.enable')}
		</button>
		<button class="btn btn-sm btn-danger" type="button" onclick={remove} disabled={busy}>
			{t('carrier.remove')}
		</button>
	</div>
{/if}
{#if error}<p class="err" role="alert">{error}</p>{/if}

<style>
	.name {
		margin: 22px 0 0;
		font-size: 30px;
		line-height: 34px;
		text-align: center;
	}
	.sub {
		margin: 4px 0 22px;
		font-size: 15px;
		color: var(--text-2);
		text-align: center;
	}
	.err {
		margin: 16px 0 0;
		width: 100%;
		font-size: 13px;
		color: var(--err);
		overflow-wrap: anywhere;
	}
	.key {
		margin-top: 22px;
		width: 100%;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.key .input {
		font-family: var(--font-mono);
		font-size: 13px;
	}
	.actions {
		margin-top: 22px;
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		justify-content: center;
	}
	.key .actions {
		margin-top: 4px;
	}
	.help {
		margin: 14px 0 0;
		width: 100%;
		font-size: 13px;
		line-height: 18px;
		color: var(--text-2);
	}
</style>
