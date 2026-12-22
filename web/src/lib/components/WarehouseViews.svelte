<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { t } from '#lib/i18n/index.svelte.ts';

	// The two views of the warehouse, as words: what is stored, and what was delivered over time.
	const views = $derived([
		{ href: resolve('/(app)/warehouse'), label: t('warehouse.register') },
		{ href: resolve('/(app)/warehouse/statistics'), label: t('stats.title') }
	]);
</script>

<nav aria-label={t('nav.warehouse')}>
	{#each views as v (v.href)}
		<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- resolved above -->
		<a href={v.href} aria-current={page.url.pathname === v.href ? 'page' : undefined}>{v.label}</a>
	{/each}
</nav>

<style>
	nav {
		display: flex;
		gap: 18px;
	}
	a {
		font-size: 15px;
		font-weight: 600;
		letter-spacing: -0.01em;
		color: var(--text-3);
		text-decoration: none;
	}
	a:hover {
		color: var(--text-2);
	}
	a[aria-current='page'] {
		color: var(--text);
	}
</style>
