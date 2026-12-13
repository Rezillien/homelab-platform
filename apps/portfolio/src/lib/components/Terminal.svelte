<!--
  A terminal window: title bar, then a `user@host path $ command` prompt line,
  then the output (children). The cursor blinks only on the last prompt.
-->
<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		title: string;
		path?: string;
		command: string;
		children: Snippet;
	}

	let { title, path = '~', command, children }: Props = $props();
</script>

<section class="window" aria-label={title}>
	<div class="bar" aria-hidden="true">
		<span class="dot"></span><span class="dot"></span><span class="dot"></span>
		<span class="title">{title}</span>
	</div>
	<div class="body">
		<p class="prompt">
			<span class="user">rezilli@kazior</span>
			<span class="path">{path}</span>
			<span aria-hidden="true">$</span>
			<span class="command">{command}</span>
		</p>
		{@render children()}
		<p class="prompt" aria-hidden="true">
			<span class="user">rezilli@kazior</span>
			<span class="path">{path}</span>
			<span>$</span>
			<span class="cursor"></span>
		</p>
	</div>
</section>

<style>
	.window {
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		overflow: hidden;
	}

	.bar {
		display: flex;
		align-items: center;
		gap: 0.4rem;
		padding: 0.5rem 0.75rem;
		border-bottom: 1px solid var(--border);
	}

	.dot {
		width: 0.75rem;
		height: 0.75rem;
		border-radius: 50%;
		background: var(--border);
	}

	.title {
		margin-left: 0.5rem;
		color: var(--muted);
		font-size: 0.875rem;
	}

	.body {
		padding: var(--space);
	}

	.prompt {
		margin: 0 0 0.75rem;
	}

	.prompt:last-child {
		margin: 0.75rem 0 0;
	}

	.user {
		color: var(--accent);
		font-weight: 700;
	}

	.path {
		color: var(--link);
	}

	.cursor {
		display: inline-block;
		width: 0.6em;
		height: 1.1em;
		vertical-align: text-bottom;
		background: var(--text);
		animation: blink 1.1s steps(1) infinite;
	}

	@keyframes blink {
		50% {
			opacity: 0;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.cursor {
			animation: none;
		}
	}
</style>
