<script lang="ts">
	import type { Snippet } from 'svelte';

	// Screen title: a sentence in large type, then one line that explains it.
	// `lead` replaces `subtitle` when the line needs markup (figures in the ink of the text).
	// `kicker` is a line of capitals above the title; `muted` ends the title in the muted tone
	// ("2 shipments" + "in stock.").
	let {
		title,
		muted,
		kicker,
		subtitle,
		lead,
		aside
	}: {
		title: string;
		muted?: string;
		kicker?: string;
		subtitle?: string;
		lead?: Snippet;
		aside?: Snippet;
	} = $props();

	// A tail that starts with a punctuation mark joins the title.
	const gap = $derived(muted && !/^[.,;:!?]/.test(muted) ? ' ' : '');
</script>

<div class="ttl">
	<div>
		{#if kicker}<p class="caps kicker">{kicker}</p>{/if}
		<h1 class="display">
			{title}{#if muted}{gap}<span class="muted">{muted}</span>{/if}
		</h1>
		{#if lead}<p>{@render lead()}</p>{:else if subtitle}<p>{subtitle}</p>{/if}
	</div>
	{#if aside}<div class="aside">{@render aside()}</div>{/if}
</div>

<style>
	.ttl {
		display: flex;
		justify-content: space-between;
		align-items: flex-end;
		gap: 12px;
		flex-wrap: wrap;
	}
	h1 {
		margin: 0;
		font-size: clamp(36px, 5vw, var(--fs-display));
		line-height: 1.04;
		letter-spacing: -0.04em;
	}
	.kicker {
		margin: 0 0 10px;
		font-size: 11px;
		color: var(--text-3);
		letter-spacing: 0.08em;
	}
	.muted {
		color: var(--text-2);
	}
	/* The line under the title, as in S.O.K: 15px, muted, its figures in the ink of the text. */
	p {
		margin: 12px 0 0;
		color: var(--text-2);
		font-size: 15px;
		line-height: 1.45;
	}
	p :global(.fig) {
		color: var(--text);
	}
	.aside {
		color: var(--text-2);
	}
</style>
