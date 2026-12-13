<!-- A screenshot of Infinimap, in the visitor's colour scheme. -->
<script lang="ts">
	import dark from '#lib/assets/infinimap-dark.jpg';
	import light from '#lib/assets/infinimap-light.jpg';

	let { eager = false }: { eager?: boolean } = $props();
</script>

<picture>
	<source srcset={light} media="(prefers-color-scheme: light)" />
	<img
		src={dark}
		width="1500"
		height="1000"
		loading={eager ? 'eager' : 'lazy'}
		alt="A part of the Infinimap world: coloured cells with an emoji and a one-word name each, such as Village, Bridge, Road, Crossroads, Market, Temple, Forest and Tavern, among empty cells still to discover."
	/>
</picture>

<style>
	picture {
		display: block;
	}

	img {
		display: block;
		width: 100%;
		height: auto;
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
</style>
