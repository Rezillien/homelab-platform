<!--
  Infinimap's live status and the way in. The prerendered page says
  "checking" with the link already there, so it works without JavaScript;
  after the check it says online (with the cell count), resting, or offline.
  "Online" means the map can be browsed: /api/config doesn't ask the model
  server, so it says nothing about whether the GPU can make new cells.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { MAP_URL, checkMap, type MapStatus } from '#lib/infinimap.ts';

	let status: MapStatus = $state({ state: 'checking' });

	onMount(() => {
		let current = true;
		void checkMap().then((s) => {
			if (current) status = s;
		});
		return () => {
			current = false;
		};
	});

	const fmt = new Intl.NumberFormat('en-GB');
</script>

<div class="launch">
	<p class="status {status.state}" aria-live="polite">
		<span class="dot" aria-hidden="true"></span>
		{#if status.state === 'checking'}
			checking whether the map is up…
		{:else if status.state === 'live' && status.restingMinutes > 0}
			map online, resting: the GPU's hourly budget is spent; new land in about
			{status.restingMinutes} min
		{:else if status.state === 'live'}
			map online · {fmt.format(status.cells)} cells to explore
		{:else}
			demo offline: the homelab is down or being worked on
		{/if}
	</p>
	{#if status.state === 'offline'}
		<a class="button quiet" href={MAP_URL} rel="external noopener">try anyway ↗</a>
	{:else}
		<a class="button" href={MAP_URL} rel="external noopener">Open the map ↗</a>
	{/if}
</div>

<style>
	.launch {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem;
	}

	.status {
		margin: 0;
		color: var(--muted);
		font-size: 0.875rem;
	}

	.dot {
		display: inline-block;
		width: 0.6rem;
		height: 0.6rem;
		margin-right: 0.35rem;
		border-radius: 50%;
		background: var(--border);
		vertical-align: 0.05em;
	}

	.live .dot {
		background: var(--accent);
		box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 25%, transparent);
	}

	.offline .dot {
		background: var(--warn);
	}

	.button {
		display: inline-block;
		padding: 0.45rem 0.9rem;
		border: 1px solid var(--accent);
		border-radius: var(--radius);
		background: var(--accent);
		color: var(--bg);
		font-weight: 700;
		text-decoration: none;
		white-space: nowrap;
	}

	.button:hover {
		filter: brightness(1.1);
	}

	.button.quiet {
		border-color: var(--border);
		background: transparent;
		color: var(--link);
		font-weight: 400;
	}
</style>
