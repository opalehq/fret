<script lang="ts">
	import InkStamp from './InkStamp.svelte';

	// The paper tag of a service in the scene (carrier, forwarder, client): its name, what it covers,
	// its account, stamped with its state.
	let {
		title,
		role,
		detail = '',
		bandLabel,
		bandValue,
		stamp,
		tone,
		sub
	}: {
		title: string;
		role: string;
		detail?: string;
		bandLabel: string;
		bandValue: string;
		stamp: string;
		tone: 'ok' | 'ko' | 'dock' | 'customs' | 'notice';
		sub: string;
	} = $props();
</script>

<div class="tag-wrap">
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
	</svg>
	<div class="halo" aria-hidden="true"></div>
	<div class="shadow">
		<article class="tag" aria-label={title}>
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
				<span>{role}</span>
			</header>
			<div class="title">{title}</div>
			{#if detail}<div class="domains">{detail}</div>{/if}
			<div class="band">
				<div class="k">{bandLabel}</div>
				<div class="v">{bandValue}</div>
			</div>
			<div class="tear" aria-hidden="true"></div>
			<div class="stub">
				<InkStamp label={stamp} top="FRET · {role}" {sub} {tone} />
			</div>
		</article>
	</div>
</div>
<div class="floor" aria-hidden="true"></div>

<style>
	/* The tag stands on the scene like the parcel labels. */
	.tag-wrap {
		position: relative;
		margin-top: 16px;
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
	.tag {
		--stub: 96px;
		background: var(--label-grad);
		color: var(--label-ink);
		border-radius: 10px;
		box-shadow: inset 0 0 0 1px var(--label-edge);
		overflow: hidden;
		mask:
			radial-gradient(circle 8px at 0 calc(100% - var(--stub)), transparent 7.5px, #000 8px) left /
				51% 100% no-repeat,
			radial-gradient(circle 8px at 100% calc(100% - var(--stub)), transparent 7.5px, #000 8px)
				right / 51% 100% no-repeat;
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
	.title {
		padding: 12px 16px 0;
		font: 650 28px/32px var(--font-display);
		letter-spacing: -0.04em;
		overflow-wrap: anywhere;
	}
	.domains {
		padding: 4px 16px 0;
		font: 10px/14px var(--font-mono);
		color: var(--label-2);
	}
	.band {
		margin-top: 12px;
		padding: 7px 16px 8px;
		background: var(--label-ink);
		color: #f4f3ec;
	}
	.band .k {
		font-size: 8px;
		line-height: 10px;
		font-weight: 600;
		letter-spacing: 0.16em;
		opacity: 0.7;
	}
	.band .v {
		font: 12px/16px var(--font-mono);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.tear {
		margin: 14px 12px 0;
		border-top: 1.5px dashed rgb(17 18 19 / 0.3);
	}
	.stub {
		height: calc(var(--stub) - 2px);
		display: grid;
		place-items: center;
	}
	.stub :global(svg) {
		transform: rotate(-6deg);
	}
	.floor {
		margin-top: 18px;
		width: 240px;
		height: 16px;
		border-radius: 50%;
		background: radial-gradient(closest-side, var(--floor), transparent);
	}
</style>
