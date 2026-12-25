<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, type Stock } from '#lib/api.ts';
	import { loadCarrierTitles, readyCarriers } from '#lib/carriers.svelte.ts';
	import { setAuthState } from '#lib/auth.ts';
	import { speed } from '#lib/format.ts';
	import { live } from '#lib/live.svelte.ts';
	import { clients } from '#lib/clients.svelte.ts';
	import { queue } from '#lib/queue.svelte.ts';
	import { scene } from '#lib/scene.svelte.ts';
	import Logo from '#lib/components/Logo.svelte';
	import { t } from '#lib/i18n/index.svelte.ts';
	import type { LayoutProps } from './$types';

	let { data, children }: LayoutProps = $props();

	const dockHref = resolve('/(app)');
	const warehouseHref = resolve('/(app)/warehouse');
	const settingsHref = resolve('/(app)/settings');
	const carriersHref = resolve('/(app)/carriers');
	// The words of the navigation, each with its count in superscript, as in S.O.K: the parcels on
	// the dock, the shipments in stock, the carriers ready to deliver.
	let stored = $state<number | null>(null);
	async function loadStored() {
		try {
			const stock = await api.get<Stock>('/warehouse/stock');
			stored = stock.stored.shipments ?? 0;
		} catch {
			stored = null;
		}
	}
	const nav = $derived([
		{ href: dockHref, label: t('nav.dock'), count: queue.loaded ? queue.files.length : null },
		{ href: warehouseHref, label: t('nav.warehouse'), count: stored },
		{ href: carriersHref, label: t('nav.carriers'), count: readyCarriers() }
	]);

	// A parcel page belongs to the dock, the statistics to the warehouse, a client to the carriers.
	const current = $derived(
		page.route.id?.startsWith('/(app)/parcels')
			? dockHref
			: page.route.id?.startsWith('/(app)/warehouse')
				? warehouseHref
				: page.route.id?.startsWith('/(app)/clients')
					? carriersHref
					: page.url.pathname
	);

	const linkLabel = $derived(t(`link.${live.state}`));

	onMount(() => {
		void loadCarrierTitles();
		void loadStored();
		queue.start();
		clients.start();
		live.connect();
		const stops = [
			live.on('package.stored', () => void loadStored()),
			live.on('package.removed', () => void loadStored()),
			live.on('warehouse.cleaned', () => void loadStored())
		];
		return () => {
			stops.forEach((stop) => stop());
			queue.stop();
			clients.stop();
			live.disconnect();
		};
	});

	// N opens a new shipment from anywhere, outside text fields.
	function onKey(e: KeyboardEvent) {
		if (e.key !== 'n' && e.key !== 'N') return;
		if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return;
		const el = e.target as HTMLElement | null;
		if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))) return;
		e.preventDefault();
		void goto(resolve('/(app)/shipments/new'));
	}

	async function logout() {
		await api.post('/auth/logout').catch(() => {});
		live.disconnect();
		setAuthState(null);
		await goto(resolve('/(gate)/login'), { replaceState: true });
	}
</script>

<svelte:window onkeydown={onKey} />

{#if scene.content}
	<!-- The light of the scene, painted on the window from the top right, as in S.O.K. -->
	<div class="light" aria-hidden="true"></div>
{/if}
<div class="shell">
	<header class="top">
		<a class="brand" href={dockHref}><Logo />Fret</a>
		<nav aria-label={t('nav.label')}>
			{#each nav as item (item.href)}
				<a href={item.href} aria-current={current === item.href ? 'page' : undefined}>
					{item.label}{#if item.count}<sup class="mono">{item.count}</sup>{/if}
				</a>
			{/each}
		</nav>
		<div class="right">
			<span class="link mono" data-state={live.state} title={linkLabel}>
				<i aria-hidden="true"></i><span>{linkLabel}</span>
				{#if queue.state && queue.state.speed > 0}<b>{speed(queue.state.speed)}</b>{/if}
			</span>
			<a
				class="icon"
				href={settingsHref}
				aria-label={t('nav.settings')}
				title={t('nav.settings')}
				aria-current={current === settingsHref ? 'page' : undefined}
			>
				<svg width="20" height="20" viewBox="0 0 24 24" fill="none" aria-hidden="true"
					><circle cx="12" cy="12" r="3" stroke="currentColor" stroke-width="1.95" /><path
						d="M13.7654 2.15224C13.3978 2 12.9319 2 12 2C11.0681 2 10.6022 2 10.2346 2.15224C9.74457 2.35523 9.35522 2.74458 9.15223 3.23463C9.05957 3.45834 9.0233 3.7185 9.00911 4.09799C8.98826 4.65568 8.70226 5.17189 8.21894 5.45093C7.73564 5.72996 7.14559 5.71954 6.65219 5.45876C6.31645 5.2813 6.07301 5.18262 5.83294 5.15102C5.30704 5.08178 4.77518 5.22429 4.35436 5.5472C4.03874 5.78938 3.80577 6.1929 3.33983 6.99993C2.87389 7.80697 2.64092 8.21048 2.58899 8.60491C2.51976 9.1308 2.66227 9.66266 2.98518 10.0835C3.13256 10.2756 3.3397 10.437 3.66119 10.639C4.1338 10.936 4.43789 11.4419 4.43786 12C4.43783 12.5581 4.13375 13.0639 3.66118 13.3608C3.33965 13.5629 3.13248 13.7244 2.98508 13.9165C2.66217 14.3373 2.51966 14.8691 2.5889 15.395C2.64082 15.7894 2.87379 16.193 3.33973 17C3.80568 17.807 4.03865 18.2106 4.35426 18.4527C4.77508 18.7756 5.30694 18.9181 5.83284 18.8489C6.07289 18.8173 6.31632 18.7186 6.65204 18.5412C7.14547 18.2804 7.73556 18.27 8.2189 18.549C8.70224 18.8281 8.98826 19.3443 9.00911 19.9021C9.02331 20.2815 9.05957 20.5417 9.15223 20.7654C9.35522 21.2554 9.74457 21.6448 10.2346 21.8478C10.6022 22 11.0681 22 12 22C12.9319 22 13.3978 22 13.7654 21.8478C14.2554 21.6448 14.6448 21.2554 14.8477 20.7654C14.9404 20.5417 14.9767 20.2815 14.9909 19.902C15.0117 19.3443 15.2977 18.8281 15.781 18.549C16.2643 18.2699 16.8544 18.2804 17.3479 18.5412C17.6836 18.7186 17.927 18.8172 18.167 18.8488C18.6929 18.9181 19.2248 18.7756 19.6456 18.4527C19.9612 18.2105 20.1942 17.807 20.6601 16.9999C21.1261 16.1929 21.3591 15.7894 21.411 15.395C21.4802 14.8691 21.3377 14.3372 21.0148 13.9164C20.8674 13.7243 20.6602 13.5628 20.3387 13.3608C19.8662 13.0639 19.5621 12.558 19.5621 11.9999C19.5621 11.4418 19.8662 10.9361 20.3387 10.6392C20.6603 10.4371 20.8675 10.2757 21.0149 10.0835C21.3378 9.66273 21.4803 9.13087 21.4111 8.60497C21.3592 8.21055 21.1262 7.80703 20.6602 7C20.1943 6.19297 19.9613 5.78945 19.6457 5.54727C19.2249 5.22436 18.693 5.08185 18.1671 5.15109C17.9271 5.18269 17.6837 5.28136 17.3479 5.4588C16.8545 5.71959 16.2644 5.73002 15.7811 5.45096C15.2977 5.17191 15.0117 4.65566 14.9909 4.09794C14.9767 3.71848 14.9404 3.45833 14.8477 3.23463C14.6448 2.74458 14.2554 2.35523 13.7654 2.15224Z"
						stroke="currentColor"
						stroke-width="1.95"
					/></svg
				>
			</a>
			{#if data.auth.mode === 'password'}
				<button
					class="icon"
					type="button"
					onclick={logout}
					aria-label={t('nav.logout')}
					title={t('nav.logout')}
				>
					<svg width="20" height="20" viewBox="0 0 16 16" fill="none" aria-hidden="true"
						><path
							d="M6 2.5H3.5a1 1 0 0 0-1 1v9a1 1 0 0 0 1 1H6M10.5 11 13.5 8l-3-3M13.5 8H6"
							stroke="currentColor"
							stroke-width="1.3"
							stroke-linecap="round"
							stroke-linejoin="round"
						/></svg
					>
				</button>
			{/if}
		</div>
	</header>
	<div class="split">
		<main>
			{@render children()}
		</main>
		{#if scene.content}
			<aside class="scene" aria-label={t('scene.label')}>
				{@render scene.content()}
			</aside>
		{/if}
	</div>
</div>

<style>
	/* The frame of S.O.K Server: the navigation across the window (76px, 36px from the edges),
	   then the list, which scrolls on its own, and the scene (36% of the width, 320 to 520px)
	   behind a hairline. Under 1000px the page scrolls and the scene follows the list. */
	.shell {
		position: relative;
		max-width: 1760px;
		height: 100dvh;
		margin: 0 auto;
		display: flex;
		flex-direction: column;
	}
	.light {
		position: fixed;
		inset: 0;
		overflow: hidden;
		pointer-events: none;
	}
	.light::before {
		content: '';
		position: absolute;
		top: -330px;
		right: -280px;
		width: 1100px;
		height: 1100px;
		border-radius: 50%;
		background: radial-gradient(closest-side, rgb(255 196 0 / var(--halo)), transparent 72%);
	}
	.top {
		height: 76px;
		flex: none;
		display: flex;
		align-items: center;
		padding: 0 36px;
	}
	.brand {
		margin-right: 44px;
		display: flex;
		flex: none;
		align-items: center;
		gap: 8px;
		font-size: 17px;
		font-weight: 700;
		text-decoration: none;
	}
	nav {
		display: flex;
		gap: 0 30px;
	}
	nav a {
		flex: none;
		font-size: 26px;
		line-height: 30px;
		font-weight: 600;
		letter-spacing: -0.035em;
		color: var(--text-3);
		text-decoration: none;
	}
	nav a:hover {
		color: var(--text-2);
	}
	nav a[aria-current='page'] {
		color: var(--text);
	}
	nav sup {
		margin-left: 3px;
		vertical-align: 14px;
		font-size: 11px;
		line-height: 0;
		font-weight: 500;
		letter-spacing: 0;
		color: var(--text-3);
	}
	nav a[aria-current='page'] sup {
		color: var(--accent-text);
	}
	.right {
		margin-left: auto;
		display: flex;
		gap: 6px;
		align-items: center;
	}
	.link {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		margin-right: 10px;
		font-size: 12px;
		color: var(--text-3);
	}
	.link b {
		font-weight: 400;
		color: var(--text);
	}
	.link i {
		width: 6px;
		height: 6px;
		border-radius: 50%;
		background: var(--text-3);
	}
	.link[data-state='open'] i {
		background: var(--ok);
	}
	.link[data-state='lost'] i {
		background: var(--err);
	}
	.icon {
		width: 36px;
		height: 36px;
		padding: 0;
		border: 0;
		border-radius: 10px;
		background: none;
		display: flex;
		align-items: center;
		justify-content: center;
		color: var(--text-3);
		cursor: pointer;
	}
	.icon:hover {
		background: var(--surface-2);
		color: var(--text);
	}
	.icon[aria-current='page'] {
		background: var(--surface-2);
		color: var(--text);
		box-shadow: inset 0 1px 0 var(--highlight);
	}
	.split {
		position: relative;
		flex: 1;
		min-height: 0;
		display: flex;
	}
	main {
		flex: 1;
		min-width: 0;
		overflow-y: auto;
		padding: 26px 28px 24px 36px;
		display: flex;
		flex-direction: column;
		gap: 24px;
	}
	.scene {
		flex: none;
		width: clamp(320px, 36%, 520px);
		overflow-y: auto;
		border-left: 1px solid var(--line);
		padding: 50px 48px 30px;
		display: flex;
		flex-direction: column;
		align-items: center;
	}
	@media (max-width: 999px) {
		.shell {
			height: auto;
			min-height: 100dvh;
		}
		.top {
			padding: 0 32px;
		}
		.brand {
			margin-right: 28px;
		}
		nav {
			gap: 0 20px;
		}
		nav a {
			font-size: 22px;
		}
		.split {
			flex-direction: column;
		}
		main {
			overflow: visible;
			padding: 26px 32px 24px;
		}
		.scene {
			width: auto;
			overflow: visible;
			border-left: 0;
			border-top: 1px solid var(--line);
			padding: 40px 32px 30px;
		}
	}
	@media (max-width: 699px) {
		.top {
			height: auto;
			flex-wrap: wrap;
			gap: 12px 20px;
			padding: 16px 20px 0;
		}
		.brand {
			margin-right: 0;
		}
		.link span {
			display: none;
		}
		main {
			padding: 12px 20px 24px;
		}
		.scene {
			padding: 32px 20px;
		}
	}
</style>
