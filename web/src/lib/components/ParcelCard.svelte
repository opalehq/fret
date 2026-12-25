<script lang="ts">
	import type { FileView } from '#lib/api.ts';
	import { bytes, clock, parcelDir, pct, percent, speed } from '#lib/format.ts';
	import { entrusted, stageOf, statusLabel } from '#lib/statuses.ts';
	import { t } from '#lib/i18n/index.svelte.ts';
	import { carrierTitle } from '#lib/carriers.svelte.ts';

	// A parcel in a dock list: a small label, the file name, and where it stands.
	let {
		file,
		selected = false,
		onselect
	}: { file: FileView; selected?: boolean; onselect?: () => void } = $props();

	const ko = $derived(stageOf(file) === 'returns');
	const dir = $derived(parcelDir(file));
	const p = $derived(percent(file.received, file.size));
	const sub = $derived(
		[file.number, carrierTitle(file.hoster), file.size > 0 ? bytes(file.size) : '']
			.filter(Boolean)
			.join(' · ')
	);
	const state = $derived(
		file.status === 'downloading' && file.size > 0
			? pct(p)
			: file.status === 'finished' && file.unpacked
				? t('status.unpacked')
				: statusLabel(file.status)
	);
	const info = $derived.by(() => {
		if (file.status === 'downloading')
			return file.speed > 0 || !entrusted(file) ? speed(file.speed) : '';
		if (file.status === 'retrying' && file.waitUntil)
			return t('card.retryAt', { time: clock(file.waitUntil) });
		if (file.status === 'waiting' && file.waitUntil)
			return t('card.customsUntil', { time: clock(file.waitUntil) });
		if (file.status === 'finished' && file.unpackError) return file.unpackError;
		if (file.choosing) return t('card.choose');
		if (file.error) return file.error;
		if (file.status === 'finished') return clock(file.updatedAt);
		return '';
	});
</script>

<button class="row" class:selected type="button" aria-pressed={selected} onclick={onselect}>
	<span class="tag" aria-hidden="true"><i></i><i class="bars"></i></span>
	<span class="main">
		<span class="name"
			>{#if dir}<span class="dir">{dir}/</span>{/if}{file.name || file.url}</span
		>
		<span class="mono sub">{sub}</span>
	</span>
	<span class="state">
		{#if ko}
			<span class="ko"
				><svg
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
				>{state}</span
			>
		{:else}
			<span class="mono now">{state}</span>
		{/if}
		{#if info}<span class="mono info" title={info}>{info}</span>{/if}
	</span>
</button>

<style>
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
	.tag {
		width: 30px;
		height: 40px;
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
		padding: 5px;
	}
	.tag i {
		display: block;
		height: 1.5px;
		background: var(--label-ink);
	}
	.tag .bars {
		height: 10px;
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
		gap: 3px;
	}
	.name {
		font-size: 17px;
		line-height: 22px;
		font-weight: 600;
		letter-spacing: -0.02em;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.dir {
		color: var(--text-3);
		font-weight: 500;
	}
	.sub {
		font-size: 12px;
		line-height: 16px;
		color: var(--text-3);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.state {
		flex: none;
		max-width: 220px;
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 2px;
	}
	.now {
		font-size: 13px;
	}
	.info {
		font-size: 12px;
		color: var(--text-3);
		max-width: 220px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.ko {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 13px;
		font-weight: 600;
		color: var(--err);
	}
	@media (max-width: 640px) {
		.state {
			max-width: 120px;
		}
	}
</style>
