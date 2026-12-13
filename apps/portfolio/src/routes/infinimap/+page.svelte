<script lang="ts">
	import { resolve } from '$app/paths';
	import MapLaunch from '#lib/components/MapLaunch.svelte';
	import MapShot from '#lib/components/MapShot.svelte';
	import { MAP_URL } from '#lib/infinimap.ts';
	import { sourceTree } from '#lib/source.ts';
</script>

<svelte:head>
	<title>Infinimap · Radosław Kazior-Papiernik</title>
	<meta
		name="description"
		content="Infinimap: an endless shared map that visitors and a small language model on my home GPU build together. How it plays, how the model is kept fast and on format, and how it runs."
	/>
</svelte:head>

<h1>Infinimap</h1>
<p class="lead">
	An endless map that visitors and a language model build together, one cell at a time, on a single
	GPU in my homelab.
</p>

<div class="hero">
	<MapShot eager />
	<MapLaunch />
</div>

<section aria-labelledby="play">
	<h2 id="play">How it plays</h2>
	<ul>
		<li>
			<strong>Click an empty cell.</strong> The model looks at the eight cells around it and proposes
			three to five things that could be there, each a one-word name, an emoji and a colour. You pick
			one; if you don't within 30 seconds, the server picks by the model's weights. The others stay in
			the cell's details as what it could have been.
		</li>
		<li>
			<strong>Double-click (or long-press) to go inside.</strong> Every cell opens into a 10×10 map of
			its own: the world has towns, a town has a market, the market has stalls. Four levels deep.
		</li>
		<li>
			<strong>The first visitor inside sets its theme</strong>, such as "busy river port", and
			everything found in there follows it.
		</li>
		<li>
			<strong>It's shared and live.</strong> Everyone sees new cells appear as they're found, and the
			queue for the GPU is visible on the map.
		</li>
	</ul>
</section>

<section aria-labelledby="model">
	<h2 id="model">Getting a small model to answer fast and on format</h2>
	<ul>
		<li>
			<strong>One consumer GPU.</strong> Qwen3.5-4B, quantised to 4 bits, runs in llama.cpp on an 8 GB
			RTX 2070 SUPER, with all layers in VRAM.
		</li>
		<li>
			<strong>Replies on format, and a plan for when they aren't.</strong> The reply's JSON Schema is
			turned into a grammar, so the model can only write the expected shape: three to five options, one
			capitalised word, an emoji, a colour from a 16-name palette, and a weight from 1 to 10. A grammar
			doesn't stop a reply from being cut off or timing out, so the server still checks every option and
			drops the ones that break a rule. If nothing usable is left, or the model fails or takes too long,
			the click fails cleanly: everyone watching is told, and the cell is free to click again. One bad
			reply never leaves a cell stuck.
		</li>
		<li>
			<strong>Short answers.</strong> Compact JSON with one-word names is about 95 tokens, less than half
			of the first version's.
		</li>
		<li>
			<strong>Speculative decoding with the model's own heads.</strong> The model's multi-token-prediction
			(MTP) heads draft the next tokens and the full model checks them in one pass. I tried a separate
			small draft model first; the built-in heads did much better.
		</li>
		<li>
			<strong>Pre-generation.</strong> While nobody is waiting, the server asks about empty cells next
			to the newest ones on maps someone is watching. A click there shows its options at once; in a test
			with a click every five seconds, more than half were instant. A real click cancels a running pre-generation.
		</li>
	</ul>
</section>

<section aria-labelledby="run">
	<h2 id="run">How it runs</h2>
	<figure>
		<svg viewBox="0 0 360 384" role="img" aria-labelledby="run-t run-d">
			<title id="run-t">The path of a click</title>
			<desc id="run-d">
				A visitor's browser reaches the edge VM over HTTPS. The edge limits POST requests per
				address and sends the request through the WireGuard tunnel into the cluster. The Infinimap
				server, in its own public namespace, queues the click and asks the model server in the
				internal ai namespace, which runs on the GPU. New cells go back to every watching browser as
				server-sent events.
			</desc>
			<defs>
				<marker
					id="run-arrow"
					viewBox="0 0 10 10"
					refX="9"
					refY="5"
					markerWidth="7"
					markerHeight="7"
					orient="auto"
				>
					<path d="M0,0 L10,5 L0,10 z" class="head" />
				</marker>
			</defs>

			<rect class="box" x="60" y="8" width="240" height="40" rx="6" />
			<text class="t" x="180" y="33">Browser · canvas page</text>
			<line class="ln" x1="180" y1="48" x2="180" y2="72" marker-end="url(#run-arrow)" />
			<text class="m" x="190" y="65" text-anchor="start">HTTPS</text>

			<rect class="box" x="40" y="76" width="280" height="58" rx="6" />
			<text class="t b" x="180" y="98">Edge VM</text>
			<text class="t" x="180" y="120">CrowdSec · POST limit per IP</text>
			<line class="tun" x1="180" y1="134" x2="180" y2="164" marker-end="url(#run-arrow)" />
			<text class="m a" x="190" y="153" text-anchor="start">WireGuard tunnel</text>

			<rect class="box hi" x="40" y="168" width="280" height="98" rx="6" />
			<text class="t b" x="180" y="190">infinimap · public namespace</text>
			<text class="t" x="180" y="212">Go server: queue, limits, GPU budget</text>
			<text class="t" x="180" y="232">pre-generation · live events (SSE)</text>
			<text class="t" x="180" y="252">snapshot every minute → disk</text>
			<line class="ln" x1="180" y1="266" x2="180" y2="290" marker-end="url(#run-arrow)" />
			<text class="m" x="190" y="283" text-anchor="start">only this path is allowed</text>

			<rect class="box" x="40" y="294" width="280" height="78" rx="6" />
			<text class="t b" x="180" y="316">llama-server · internal ai namespace</text>
			<text class="t" x="180" y="338">Qwen3.5-4B · grammar · MTP</text>
			<text class="t a" x="180" y="358">one GPU, one request at a time</text>
		</svg>
		<figcaption>
			The click goes in through the same edge and tunnel as every public app. The model server isn't
			public: a NetworkPolicy lets only the game's namespace reach it.
		</figcaption>
	</figure>
	<ul>
		<li>
			<strong>One GPU, shared fairly.</strong> It does one cell at a time. Each address can have two cells
			pending and ten clicks a minute, and the edge adds its own limit on top. A budget of 300 model calls
			an hour keeps the GPU from running flat out; when it's spent, the map says it's resting and when
			new land comes back, while pre-generated cells still open.
		</li>
		<li>
			<strong>Small and boring on purpose.</strong> The server is Go with only the standard library; the
			page is plain HTML, CSS and JavaScript on a canvas, with a strict Content Security Policy and no
			third-party anything.
		</li>
		<li>
			<strong>The world survives restarts.</strong> It lives in memory and is written to disk as gzipped
			JSON every minute when it changed, and on shutdown: a temporary file, synced, then renamed over
			the old one, so a crash leaves the last good copy.
		</li>
		<li>
			<strong>Deploys are merge requests.</strong> A merge to main builds the image, and CI opens a merge
			request that moves the deployed tag to that build. Merging it deploys, through Flux.
		</li>
		<li>
			<strong>Typed text is filtered.</strong> Themes go through a word filter that sees through case,
			accents, look-alike digits, repeated and spaced-out letters, in English and Polish.
		</li>
	</ul>
	<p>
		What the map processes about you (very little: no cookies, no analytics) is on its <a
			href="{MAP_URL}/privacy.html"
			rel="external noopener"
		>
			privacy page
		</a>. For the platform underneath, see
		<a href={resolve('/architecture')}>how the homelab is built →</a>. The code is in
		<a href={sourceTree('apps/infinimap')} rel="external noopener">
			infinimap/ in the public repository ↗
		</a>.
	</p>
</section>

<style>
	h1 {
		margin: 0;
		font-size: clamp(1.5rem, 5vw, 2.25rem);
		line-height: 1.2;
	}

	h2 {
		margin: calc(var(--space) * 2) 0 var(--space);
		padding-bottom: 0.25rem;
		border-bottom: 1px solid var(--border);
		font-size: 1.25rem;
		color: var(--accent);
	}

	.lead {
		color: var(--muted);
	}

	.hero {
		display: grid;
		gap: 0.75rem;
		padding: var(--space);
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}

	li + li {
		margin-top: 0.5rem;
	}

	figure {
		margin: 0 0 var(--space);
	}

	svg {
		display: block;
		width: 100%;
		max-width: 30rem;
		height: auto;
		margin: 0 auto;
		font-family: var(--font-mono);
	}

	figcaption {
		margin-top: 0.5rem;
		color: var(--muted);
		font-size: 0.875rem;
	}

	.box {
		fill: var(--surface);
		stroke: var(--border);
		stroke-width: 1.5;
	}

	.hi {
		stroke: var(--accent);
	}

	.t {
		fill: var(--text);
		font-size: 11.5px;
		text-anchor: middle;
	}

	.m {
		fill: var(--muted);
		font-size: 10.5px;
	}

	.b {
		font-weight: 700;
	}

	.a {
		fill: var(--accent);
	}

	.ln {
		stroke: var(--muted);
		stroke-width: 1.5;
	}

	.tun {
		stroke: var(--accent);
		stroke-width: 2;
		stroke-dasharray: 5 4;
	}

	.head {
		fill: var(--muted);
	}
</style>
