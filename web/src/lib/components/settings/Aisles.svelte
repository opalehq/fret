<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { api, ApiError, type Aisle, type AisleSettings } from '#lib/api.ts';
	import { carrierList, carrierTitle, loadCarrierTitles } from '#lib/carriers.svelte.ts';
	import { errorMessage } from '#lib/errors.ts';
	import { t } from '#lib/i18n/index.svelte.ts';

	// The aisles are edited locally, then saved together: their order is part of the setting.
	let { onsaved }: { onsaved: () => void } = $props();

	// An aisle as typed: each kind of rule is a line of values separated by commas.
	interface Row {
		id: number;
		name: string;
		dir: string;
		extensions: string;
		carriers: string;
		words: string;
	}

	let nextId = 0;
	let rows = $state<Row[]>([]);
	let saved = $state<string | null>(null); // the aisles as the server last answered
	let busy = $state(false);
	let error = $state('');

	const list = (s: string) =>
		s
			.split(',')
			.map((v) => v.trim())
			.filter(Boolean);
	// Carriers are typed by the name on screen ("Google Drive") and saved by their identifier.
	const carrierId = (v: string) =>
		carrierList().find((c) => c.title.toLowerCase() === v.toLowerCase())?.name ?? v;

	const toWire = (r: Row): Aisle => ({
		name: r.name.trim(),
		dir: r.dir.trim(),
		extensions: list(r.extensions),
		carriers: list(r.carriers).map(carrierId),
		words: list(r.words)
	});
	const wire = $derived(JSON.stringify(rows.map(toWire)));
	const dirty = $derived(saved !== null && wire !== saved);

	function show(s: AisleSettings) {
		rows = s.aisles.map((a) => ({
			id: nextId++,
			name: a.name,
			dir: a.dir,
			extensions: a.extensions.join(', '),
			carriers: a.carriers.map(carrierTitle).join(', '),
			words: a.words.join(', ')
		}));
		saved = JSON.stringify(rows.map(toWire));
	}
	const message = (err: unknown) =>
		err instanceof ApiError ? errorMessage(err) : t('error.generic');

	onMount(async () => {
		try {
			await loadCarrierTitles();
			show(await api.get<AisleSettings>('/settings/aisles'));
		} catch (err) {
			error = message(err);
		}
	});

	function add() {
		rows.push({ id: nextId++, name: '', dir: '', extensions: '', carriers: '', words: '' });
	}
	async function move(e: MouseEvent, i: number, by: number) {
		const button = e.currentTarget as HTMLButtonElement;
		const [r] = rows.splice(i, 1);
		rows.splice(i + by, 0, r);
		// At the top or the bottom the button is disabled: the focus goes to the other arrow.
		await tick();
		if (button.disabled)
			button.parentElement?.querySelector<HTMLButtonElement>('button:enabled')?.focus();
		else button.focus();
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			const sent = wire;
			const res = await api.put<AisleSettings>('/settings/aisles', { aisles: rows.map(toWire) });
			if (wire === sent) show(res);
			else saved = sent; // edited meanwhile: keep what was typed, still to save
			onsaved();
		} catch (err) {
			error = message(err);
		} finally {
			busy = false;
		}
	}
</script>

{#snippet rule(r: Row, key: 'extensions' | 'carriers' | 'words', placeholder: string)}
	<div class="field">
		<label for="aisle-{key}-{r.id}">{t(`aisle.${key}`)}</label>
		<input
			id="aisle-{key}-{r.id}"
			class="input"
			spellcheck="false"
			autocomplete="off"
			{placeholder}
			bind:value={r[key]}
		/>
	</div>
{/snippet}

<form onsubmit={save}>
	<p class="hint">{t('aisle.hint')}</p>
	{#each rows as r, i (r.id)}
		<div class="aisle" role="group" aria-label={r.name || t('aisle.new')}>
			<div class="where">
				<div class="field">
					<label for="aisle-name-{r.id}">{t('aisle.name')}</label>
					<input
						id="aisle-name-{r.id}"
						class="input"
						required
						maxlength="60"
						autocomplete="off"
						placeholder={t('aisle.namePlaceholder')}
						bind:value={r.name}
					/>
				</div>
				<div class="field">
					<label for="aisle-dir-{r.id}">{t('aisle.dir')}</label>
					<div class="dir">
						<span class="mono">{t('shipment.warehousePrefix')}</span>
						<input
							id="aisle-dir-{r.id}"
							class="input"
							required
							spellcheck="false"
							autocomplete="off"
							placeholder={t('aisle.dirPlaceholder')}
							bind:value={r.dir}
						/>
					</div>
				</div>
			</div>
			<div class="rules">
				{@render rule(r, 'extensions', 'mkv, mp4')}
				{@render rule(r, 'carriers', '1fichier, MEGA')}
				{@render rule(r, 'words', 's01, 1080p')}
			</div>
			<div class="row">
				<button
					class="btn btn-sm"
					type="button"
					aria-label={t('aisle.up')}
					title={t('aisle.up')}
					disabled={i === 0}
					onclick={(e) => move(e, i, -1)}>↑</button
				>
				<button
					class="btn btn-sm"
					type="button"
					aria-label={t('aisle.down')}
					title={t('aisle.down')}
					disabled={i === rows.length - 1}
					onclick={(e) => move(e, i, 1)}>↓</button
				>
				<button class="btn btn-sm btn-danger" type="button" onclick={() => rows.splice(i, 1)}
					>{t('common.delete')}</button
				>
			</div>
		</div>
	{/each}
	<div class="row">
		<button class="btn btn-sm" type="button" disabled={saved === null} onclick={add}
			>+ {t('aisle.add')}</button
		>
		{#if rows.length || dirty}
			<button class="btn btn-sm btn-primary" type="submit" disabled={busy || !dirty}
				>{t('aisle.save')}</button
			>
		{/if}
		{#if dirty}<span class="dirty">{t('settings.unsaved')}</span>{/if}
	</div>
	{#if error}<p class="alert" role="alert">{error}</p>{/if}
</form>

<style>
	.hint {
		margin: 2px 0 10px;
		max-width: 600px;
		font-size: 13px;
		line-height: 1.5;
		color: var(--text-3);
	}
	.aisle {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 14px 0;
		border-bottom: 1px solid var(--line);
	}
	.where,
	.rules {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 12px 16px;
	}
	.rules {
		grid-template-columns: repeat(3, minmax(0, 1fr));
	}
	.input {
		min-width: 0;
		padding: 6px 10px;
		font-size: 13px;
	}
	.dir {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	.dir .mono {
		color: var(--text-2);
	}
	.dir .input {
		flex: 1;
	}
	.row {
		display: flex;
		align-items: center;
		gap: 10px;
		margin-top: 6px;
	}
	form > .row {
		margin-top: 14px;
	}
	.dirty {
		font-size: 13px;
		color: var(--warn);
	}
	@media (max-width: 760px) {
		.where,
		.rules {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
