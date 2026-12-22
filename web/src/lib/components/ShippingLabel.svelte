<script lang="ts" module>
	import { shipmentDir, shipmentName } from '#lib/shipments.ts';
	import type { Tone } from '#lib/statuses.ts';

	/** A stamp left on the tracking stub by a step of the parcel's journey. */
	export interface StampMark {
		label: string;
		/** Second line: time, door. */
		sub: string;
		tone: Tone;
	}
</script>

<script lang="ts">
	import type { FileView, PackageView } from '#lib/api.ts';
	import { bytes, NONE, parcelDir } from '#lib/format.ts';
	import { priorityLabel } from '#lib/statuses.ts';
	import { carrierTitle } from '#lib/carriers.svelte.ts';
	import { t } from '#lib/i18n/index.svelte.ts';
	import Barcode from './Barcode.svelte';
	import InkStamp from './InkStamp.svelte';
	import { inkOf } from '#lib/ink.ts';

	// The parcel label, the object shown in the scene: a shipping label with its routing band,
	// barcode and tracking stub. The stub carries the stamps of the last steps (oldest first).
	let {
		file,
		pkg,
		door = null,
		stamps
	}: {
		file: FileView;
		pkg?: PackageView | null;
		door?: number | null;
		stamps: StampMark[];
	} = $props();

	// Position of the parcel in its shipment ("2/3"), as on a multi-parcel consignment.
	const position = $derived.by(() => {
		const files = pkg?.files ?? [];
		const i = files.findIndex((f) => f.id === file.id);
		return files.length > 1 && i >= 0
			? `${i + 1}/${files.length}`
			: `1/${Math.max(1, files.length)}`;
	});
	const shown = $derived(stamps.slice(-3));
	const old = $derived(shown.slice(0, -1));
	const current = $derived(shown.at(-1));
	const dest = $derived.by(() => {
		const dir = [shipmentDir(pkg), parcelDir(file)].filter(Boolean).join('/');
		return t('shipment.warehousePrefix') + (dir ? `${dir}/` : '');
	});
	const service = $derived(pkg ? priorityLabel(pkg.priority).toUpperCase() : NONE);
	// Human-readable line under the barcode: number, then registration day and time (DDMM HHMM).
	const readable = $derived.by(() => {
		const d = new Date(file.createdAt);
		const p2 = (n: number) => String(n).padStart(2, '0');
		const stamp = Number.isNaN(d.getTime())
			? ''
			: ` ${p2(d.getDate())}${p2(d.getMonth() + 1)} ${p2(d.getHours())}${p2(d.getMinutes())}`;
		return file.number.replace('-', ' ') + stamp;
	});

	// A 2D code drawn from the parcel number: a finder border (full left and bottom edges,
	// alternating top and right edges) and data cells from a small deterministic generator.
	const matrix = $derived.by(() => {
		const n = 12;
		let x = [...file.number].reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7);
		const cells: boolean[] = [];
		for (let r = 0; r < n; r++)
			for (let c = 0; c < n; c++) {
				x = (x * 1103515245 + 12345) >>> 0;
				let on = ((x >>> 16) & 1) === 0;
				if (c === 0 || r === n - 1) on = true;
				else if (r === 0) on = c % 2 === 0;
				else if (c === n - 1) on = r % 2 === 1;
				cells.push(on);
			}
		return cells;
	});
</script>

<div class="label-wrap">
	<svg width="0" height="0" class="defs" aria-hidden="true">
		<filter id="fret-ink" x="-10%" y="-10%" width="120%" height="120%">
			<feTurbulence type="fractalNoise" baseFrequency="0.85" numOctaves="2" seed="7" result="n" />
			<feColorMatrix
				in="n"
				type="matrix"
				values="0 0 0 0 0  0 0 0 0 0  0 0 0 0 0  0 0 0 -1.5 1.62"
				result="m"
			/>
			<feComposite in="SourceGraphic" in2="m" operator="in" result="s" />
			<feDisplacementMap in="s" in2="n" scale="0.9" />
		</filter>
		<filter id="fret-ink-old" x="-10%" y="-10%" width="120%" height="120%">
			<feTurbulence type="fractalNoise" baseFrequency="0.9" numOctaves="2" seed="3" result="n" />
			<feColorMatrix
				in="n"
				type="matrix"
				values="0 0 0 0 0  0 0 0 0 0  0 0 0 0 0  0 0 0 -2.2 1.85"
				result="m"
			/>
			<feComposite in="SourceGraphic" in2="m" operator="in" result="s" />
			<feDisplacementMap in="s" in2="n" scale="1.3" />
		</filter>
	</svg>
	<div class="halo" aria-hidden="true"></div>
	<div class="shadow">
		<article class="label" aria-label={t('card.number', { number: file.number })}>
			<header class="head">
				<span class="brand"
					><svg
						viewBox="0 0 512 508"
						width="13"
						height="13"
						fill="none"
						stroke="currentColor"
						stroke-width="48"
						stroke-linejoin="round"
						stroke-linecap="round"
						aria-hidden="true"
						><path d="M124 121 256 62 442 146 256 229 70 146 70 360 256 446 442 360 442 146" /><path
							d="M256 284V446"
						/></svg
					>FRET</span
				>
				<span>{position}</span>
			</header>

			<div class="id">
				<div>
					<div class="k">{t('tag.parcel')}</div>
					<div class="number">{file.number}</div>
				</div>
				<div class="matrix" aria-hidden="true">
					{#each matrix as on, i (i)}<span class:on></span>{/each}
				</div>
			</div>
			<div class="name">{file.name || file.url}</div>

			<div class="route">
				<div class="door">
					<div class="k">{t('tag.door')}</div>
					<div class="big">{door ? String(door).padStart(2, '0') : NONE}</div>
				</div>
				<div class="to">
					<div>
						<div class="k">{t('tag.to')}</div>
						<div class="v">{dest}</div>
					</div>
					<div class="v weight">{file.size > 0 ? bytes(file.size) : NONE}</div>
				</div>
			</div>

			<div class="cells">
				<div>
					<div class="k">{t('tag.from')}</div>
					<div class="v">{carrierTitle(file.hoster)}</div>
				</div>
				<div>
					<div class="k">{t('tag.shipment')}</div>
					<div class="v">{pkg ? shipmentName(pkg) : NONE}</div>
				</div>
				<div>
					<div class="k">{t('tag.service')}</div>
					<div class="v">{service}</div>
				</div>
			</div>

			<div class="code"><Barcode value={file.number} size={60} /></div>
			<div class="readable">{readable}</div>

			<div class="tear" aria-hidden="true"></div>
			<div class="stub-head">
				<span>{t('tag.stub')}</span><span class="mono">{file.number}</span>
			</div>
			<div class="stub">
				{#if old[0]}
					<svg
						class="postmark"
						viewBox="0 0 150 80"
						width="150"
						height="80"
						role="img"
						aria-label="{old[0].label} {old[0].sub}"
					>
						<g filter="url(#fret-ink-old)" fill="none" stroke={inkOf(old[0].tone)}>
							<circle cx="40" cy="40" r="35" stroke-width="2" />
							<circle cx="40" cy="40" r="25" stroke-width="1" />
							<path
								d="M82 26q8-5 16 0t16 0t16 0t16 0M82 36q8-5 16 0t16 0t16 0t16 0M82 46q8-5 16 0t16 0t16 0t16 0M82 56q8-5 16 0t16 0t16 0t16 0"
								stroke-width="1.6"
							/>
							<path id="fret-pm-top" d="M10 40A30 30 0 0 1 70 40" stroke="none" />
							<path id="fret-pm-bot" d="M12 40A28 28 0 0 0 68 40" stroke="none" />
							<g fill={inkOf(old[0].tone)} stroke="none" class="ink-text">
								<text font-size="7.5" letter-spacing="1.6"
									><textPath href="#fret-pm-top" startOffset="50%" text-anchor="middle"
										>{old[0].label.toUpperCase()}</textPath
									></text
								>
								<text font-size="6.5" letter-spacing="1.4"
									><textPath href="#fret-pm-bot" startOffset="50%" text-anchor="middle"
										>FRET · QUAI</textPath
									></text
								>
								<text x="40" y="44" font-size="11" text-anchor="middle"
									>{old[0].sub.toUpperCase()}</text
								>
							</g>
						</g>
					</svg>
				{/if}
				{#if old[1]}
					<svg
						class="rect"
						viewBox="0 0 124 44"
						width="124"
						height="44"
						role="img"
						aria-label="{old[1].label} {old[1].sub}"
					>
						<g filter="url(#fret-ink-old)">
							<rect
								x="1.5"
								y="1.5"
								width="121"
								height="41"
								rx="3"
								fill="none"
								stroke={inkOf(old[1].tone)}
								stroke-width="2"
							/>
							<rect
								x="5"
								y="5"
								width="114"
								height="34"
								rx="1.5"
								fill="none"
								stroke={inkOf(old[1].tone)}
								stroke-width="0.8"
							/>
							<g fill={inkOf(old[1].tone)} text-anchor="middle" class="ink-text">
								<text x="62" y="21" font-size="10.5" font-weight="700" letter-spacing="1.2"
									>{old[1].label.toUpperCase()}</text
								>
								<text x="62" y="32" font-size="7" letter-spacing="1.4"
									>{old[1].sub.toUpperCase()}</text
								>
							</g>
						</g>
					</svg>
				{/if}
				{#if current}
					<div class="current">
						<InkStamp
							label={current.label}
							top="FRET · {file.number}"
							sub={current.sub}
							tone={current.tone}
						/>
					</div>
				{/if}
			</div>
		</article>
	</div>
</div>

<style>
	.label-wrap {
		position: relative;
		width: 272px;
		transform: rotate(-1.5deg);
	}
	.defs {
		position: absolute;
	}
	.halo {
		position: absolute;
		inset: 10% -14% 0;
		border-radius: 50%;
		background: radial-gradient(closest-side, var(--ambient), transparent);
		filter: blur(10px);
	}
	.shadow {
		position: relative;
		filter: drop-shadow(0 1px 0 rgb(0 0 0 / 0.35)) drop-shadow(0 22px 22px var(--label-shadow));
	}
	.label {
		--notch: 326px;
		background: var(--label-grad);
		color: var(--label-ink);
		border-radius: 10px;
		box-shadow: inset 0 0 0 1px var(--label-edge);
		mask:
			radial-gradient(circle 8px at 0 var(--notch), transparent 7.5px, #000 8px) left / 51% 100%
				no-repeat,
			radial-gradient(circle 8px at 100% var(--notch), transparent 7.5px, #000 8px) right / 51% 100%
				no-repeat;
		overflow: hidden;
	}
	.k {
		font-size: 8px;
		line-height: 10px;
		font-weight: 600;
		letter-spacing: 0.16em;
		color: var(--label-2);
	}
	.v {
		font-family: var(--font-mono);
		font-size: 10px;
		line-height: 14px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 11px 16px 9px;
		border-bottom: 3px solid var(--label-ink);
		font: 600 10px/12px var(--font-mono);
		letter-spacing: 0.08em;
	}
	.brand {
		display: flex;
		align-items: center;
		gap: 6px;
		letter-spacing: 0.18em;
	}
	.id {
		display: flex;
		gap: 12px;
		padding: 10px 16px 0;
	}
	.id > div:first-child {
		flex: 1;
		min-width: 0;
	}
	.number {
		font: 500 34px/38px var(--font-mono);
		letter-spacing: -0.045em;
	}
	.matrix {
		width: 48px;
		height: 48px;
		flex: none;
		display: grid;
		grid-template-columns: repeat(12, minmax(0, 1fr));
	}
	.matrix .on {
		background: var(--label-ink);
	}
	.name {
		padding: 6px 16px 10px;
		font-size: 12px;
		line-height: 16px;
		font-weight: 600;
		color: #2c2c29;
		word-break: break-all;
		display: -webkit-box;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
		min-height: 42px;
	}
	.route {
		display: flex;
		background: var(--label-ink);
		color: #f4f3ec;
	}
	.route .k {
		color: inherit;
		opacity: 0.7;
	}
	.door {
		padding: 7px 16px 8px;
		border-right: 1px solid rgb(244 243 236 / 0.2);
	}
	.big {
		font: 600 38px/40px var(--font-mono);
		letter-spacing: -0.03em;
	}
	.to {
		flex: 1;
		min-width: 0;
		padding: 8px 14px;
		display: flex;
		flex-direction: column;
		justify-content: space-between;
	}
	.to .v {
		font-size: 12px;
		line-height: 16px;
	}
	.weight {
		text-align: right;
		font-weight: 600;
	}
	.cells {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		border-bottom: 2px solid var(--label-ink);
	}
	.cells > div {
		padding: 6px 8px 6px 12px;
		min-width: 0;
	}
	.cells > div:first-child {
		padding-left: 16px;
	}
	.cells > div + div {
		border-left: 1px solid var(--label-line);
	}
	.code {
		margin: 10px 16px 0;
		height: 44px;
		overflow: hidden;
		line-height: 44px;
	}
	.code :global(.bc) {
		line-height: 44px;
	}
	.readable {
		padding: 3px 16px 12px;
		text-align: center;
		font: 9px/12px var(--font-mono);
		letter-spacing: 0.3em;
		color: var(--label-2);
	}
	.tear {
		margin: 0 12px;
		border-top: 1.5px dashed rgb(17 18 19 / 0.3);
	}
	.stub-head {
		padding: 8px 16px 0;
		display: flex;
		justify-content: space-between;
		font-size: 8px;
		line-height: 10px;
		font-weight: 600;
		letter-spacing: 0.16em;
		color: var(--label-2);
	}
	.stub-head .mono {
		font-size: 8px;
		letter-spacing: 0.04em;
	}
	.stub {
		position: relative;
		height: 122px;
	}
	.stub svg,
	.stub .current {
		position: absolute;
	}
	.current :global(svg) {
		display: block;
	}
	.ink-text {
		font-family: var(--font-mono);
		font-weight: 600;
	}
	.postmark {
		top: 10px;
		left: 6px;
		transform: rotate(-9deg);
		opacity: 0.5;
	}
	.rect {
		top: 8px;
		left: 140px;
		transform: rotate(7deg);
		opacity: 0.55;
	}
	.current {
		top: 44px;
		left: 70px;
		transform: rotate(-6deg);
	}
</style>
