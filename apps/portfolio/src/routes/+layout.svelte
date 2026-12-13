<script lang="ts">
	import { resolve } from '$app/paths';
	import favicon from '#lib/assets/favicon.svg';
	import { extraPages } from '#lib/site.ts';
	import '../app.css';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
</script>

<svelte:head>
	<link rel="icon" href={favicon} type="image/svg+xml" />
</svelte:head>

<a class="skip-link" href="#content">Skip to content</a>

<nav aria-label="Main">
	<a href={resolve('/')} aria-label="Home">~</a>
	<a href={resolve('/infinimap')}>infinimap</a>
	<a href={resolve('/architecture')}>architecture</a>
	{#each extraPages as p (p.path)}
		<a href={resolve(p.path)}>{p.name}</a>
	{/each}
</nav>

<main id="content">
	{@render children()}
</main>

<footer>
	<p>© Radosław Kazior-Papiernik · built with SvelteKit, served from a small edge VM</p>
</footer>

<style>
	/* Wrap between links on narrow screens, never inside one (body has
	   overflow-wrap: anywhere, which would split even "cv"). */
	nav {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem calc(var(--space) * 1.25);
		max-width: 52rem;
		margin: 0 auto;
		padding: var(--space) var(--space) 0;
	}

	nav a {
		white-space: nowrap;
	}

	main {
		width: 100%;
		max-width: 52rem;
		margin: 0 auto;
		padding: calc(var(--space) * 2) var(--space);
	}

	footer {
		padding: var(--space);
		text-align: center;
		color: var(--muted);
		font-size: 0.875rem;
	}

	footer p {
		margin: 0;
	}
</style>
