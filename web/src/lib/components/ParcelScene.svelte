<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { FileView, PackageView } from '#lib/api.ts';
	import ShippingLabel, { type StampMark } from './ShippingLabel.svelte';

	// What the scene shows for a parcel: its label laid on a drop zone (four floor-marking
	// corners), its shadow on the floor, the zone's name, the name of what is shown in large type
	// (as in S.O.K's scene), then the details passed as children.
	let {
		file,
		pkg,
		door = null,
		stamps,
		caption,
		title,
		children
	}: {
		file: FileView;
		pkg?: PackageView | null;
		door?: number | null;
		stamps: StampMark[];
		caption: string;
		title?: string;
		children?: Snippet;
	} = $props();
</script>

<div class="zone">
	<span class="corner tl" aria-hidden="true"></span>
	<span class="corner tr" aria-hidden="true"></span>
	<span class="corner bl" aria-hidden="true"></span>
	<span class="corner br" aria-hidden="true"></span>
	<ShippingLabel {file} {pkg} {door} {stamps} />
</div>
<div class="floor" aria-hidden="true"></div>
<div class="caps">{caption}</div>
{#if title}<!-- A file name breaks after its dots and dashes, not in the middle of a word. -->
	<h2 class="display title">
		{#each title.split(/(?<=[._-])/) as part, i (i)}{part}<wbr />{/each}
	</h2>{/if}
{@render children?.()}

<style>
	.zone {
		position: relative;
		width: 344px;
		max-width: 100%;
		padding: 24px 0 22px;
		display: flex;
		justify-content: center;
	}
	.corner {
		position: absolute;
		width: 22px;
		height: 22px;
		border: 0 solid var(--paint);
	}
	.tl {
		top: 0;
		left: 0;
		border-top-width: 2px;
		border-left-width: 2px;
	}
	.tr {
		top: 0;
		right: 0;
		border-top-width: 2px;
		border-right-width: 2px;
	}
	.bl {
		bottom: 0;
		left: 0;
		border-bottom-width: 2px;
		border-left-width: 2px;
	}
	.br {
		bottom: 0;
		right: 0;
		border-bottom-width: 2px;
		border-right-width: 2px;
	}
	.floor {
		margin-top: 10px;
		width: 260px;
		height: 18px;
		border-radius: 50%;
		background: radial-gradient(closest-side, var(--floor), transparent);
	}
	.caps {
		margin-top: 6px;
		text-align: center;
	}
	.title {
		margin: 6px 0 0;
		max-width: 100%;
		font-size: 30px;
		line-height: 1.1;
		text-align: center;
		overflow-wrap: anywhere;
	}
</style>
