<script lang="ts">
	import { resolve } from '$app/paths';
	import MapLaunch from '#lib/components/MapLaunch.svelte';
	import MapShot from '#lib/components/MapShot.svelte';
	import Terminal from '#lib/components/Terminal.svelte';
	import { contact, extraPages } from '#lib/site.ts';
	import { sourceTree } from '#lib/source.ts';
</script>

<svelte:head>
	<title>Radosław Kazior-Papiernik · DevOps and platform engineering</title>
	<meta
		name="description"
		content="Radosław Kazior-Papiernik, DevOps engineer: Infinimap, a shared map an AI model builds on my home GPU; AgentView, a read-only cluster view for AI tools; and how my GitOps homelab is built and kept safe."
	/>
</svelte:head>

<h1>Radosław Kazior-Papiernik</h1>
<p class="lead">DevOps and platform engineering</p>
<p class="intro">
	At UBS I standardised CI/CD across 40+ repositories with reusable GitLab templates. This homelab
	shows how I design, deploy and run a platform end to end.
</p>

<Terminal title="about" command="cat about.txt">
	<p>
		I build and run infrastructure. At home that's a small Kubernetes platform: k3s on Proxmox,
		deployed by Flux from git, secrets encrypted with sops, guard rails that stop any tool or typo
		from reaching production unreviewed, and a public edge VM that reaches the cluster through a
		WireGuard tunnel, with no ports open at home.
	</p>
	<p>
		All of it is open source as <a href={sourceTree()} rel="external noopener">homelab-platform</a>:
		the apps, the Helm charts, the Flux tree and the checks, with images and releases built on
		GitHub.
	</p>
	<p>
		The page you're reading is served straight from that edge VM, so it stays up even when the
		homelab is down. The map below runs in the homelab itself.
	</p>
</Terminal>

<Terminal title="projects" command="ls ~/projects">
	<article class="project featured" aria-labelledby="p-infinimap">
		<h2 id="p-infinimap"><a href={resolve('/infinimap')}>infinimap/</a></h2>
		<p>
			An endless map that visitors and a language model build together. Click an empty cell and the
			model, running on one GPU in my homelab, proposes what's there; you pick one. Every cell opens
			into a map of its own, four levels deep, and everyone sees new land appear live.
		</p>
		<a class="shot" href={resolve('/infinimap')} aria-label="How Infinimap works">
			<MapShot eager />
		</a>
		<MapLaunch />
		<p class="more">
			<a href={resolve('/infinimap')}>How it works →</a> ·
			<a href={sourceTree('apps/infinimap')} rel="external noopener">source ↗</a>
		</p>
	</article>

	<article class="project" aria-labelledby="p-agentview">
		<h2 id="p-agentview">
			<a href={sourceTree('apps/agentview')} rel="external noopener">agentview/</a>
		</h2>
		<p>
			A Kubernetes operator that is also an MCP server: it gives AI coding tools a read-only view of
			a cluster, filtered by a policy kept in git. Secrets, env values and exec never pass, logs are
			scrubbed, and a hidden object looks the same as a missing one.
		</p>
		<p class="more">
			<a href={sourceTree('docs/agentview.md')} rel="external noopener">How it works ↗</a> ·
			<a href={sourceTree('apps/agentview')} rel="external noopener">source ↗</a>
		</p>
	</article>

	<article class="project" aria-labelledby="p-homelab">
		<h2 id="p-homelab"><a href={resolve('/architecture')}>homelab-platform/</a></h2>
		<p>
			The platform all of this runs on: network zones, the edge and its tunnel, GitOps deploys, and
			guard rails that let any tool propose a change but none apply it.
		</p>
		<p class="more">
			<a href={resolve('/architecture')}>How it's built →</a> ·
			<a href={sourceTree()} rel="external noopener">source ↗</a>
		</p>
	</article>
</Terminal>

<Terminal title="pages" command="ls ~">
	<ul class="ls">
		<li>
			<a class="name" href={resolve('/infinimap')}>infinimap/</a> the GPU map game: how it plays and how
			it's built
		</li>
		<li>
			<a class="name" href={resolve('/architecture')}>architecture/</a> how the homelab is built, deployed
			and kept safe
		</li>
		{#each extraPages as p (p.path)}
			<li>
				<a class="name" href={resolve(p.path)}>{p.name}/</a>
				{p.blurb}
			</li>
		{/each}
	</ul>
</Terminal>

<Terminal title="contact" command="cat contact.txt">
	<ul class="ls">
		{#each contact as c (c.href)}
			<li><a href={c.href} rel="me external noopener">{c.text}</a></li>
		{/each}
	</ul>
</Terminal>

<style>
	h1 {
		margin: 0;
		font-size: clamp(1.5rem, 5vw, 2.25rem);
		line-height: 1.2;
	}

	.lead {
		margin: 0.25rem 0 0.75rem;
		color: var(--muted);
	}

	.intro {
		max-width: 40rem;
		margin: 0 0 calc(var(--space) * 1.5);
	}

	:global(.window) + :global(.window) {
		margin-top: calc(var(--space) * 1.5);
	}

	.project h2 {
		margin: 0 0 0.25rem;
		font-size: 1.05rem;
	}

	.project h2 a {
		font-weight: 700;
	}

	.project p {
		margin: 0 0 0.75rem;
	}

	.project + .project {
		margin-top: calc(var(--space) * 1.25);
		padding-top: calc(var(--space) * 1.25);
		border-top: 1px dashed var(--border);
	}

	.shot {
		display: block;
		margin-bottom: 0.75rem;
	}

	.shot:hover :global(img) {
		border-color: var(--link);
	}

	.more {
		margin: 0.5rem 0 0;
		font-size: 0.875rem;
	}

	.project .more {
		margin-bottom: 0;
	}

	.ls {
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.ls li + li {
		margin-top: 0.4rem;
	}

	.name {
		color: var(--link);
		font-weight: 700;
	}
</style>
