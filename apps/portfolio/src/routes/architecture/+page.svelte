<script lang="ts">
	import { resolve } from '$app/paths';
	import { extraPages } from '#lib/site.ts';
	import { sourceTree } from '#lib/source.ts';
</script>

<svelte:head>
	<title>Architecture · Radosław Kazior-Papiernik</title>
	<meta
		name="description"
		content="How my homelab is built: network zones, an edge VM behind a WireGuard tunnel, GitOps deploys, and guard rails that let tools propose while I apply."
	/>
</svelte:head>

<h1>How the homelab is built</h1>
<p class="lead">
	A small Kubernetes platform at home, run the way I'd run one at work: everything in git, nothing
	public by accident, and no single credential that can change everything.
</p>

<section aria-labelledby="zones">
	<h2 id="zones">Network zones and the public path</h2>
	<figure>
		<svg viewBox="0 0 360 486" role="img" aria-labelledby="zones-t zones-d">
			<title id="zones-t">Network zones and the public path</title>
			<desc id="zones-d">
				Visitors reach an edge VM at Hetzner over HTTPS. The cluster at home dials out to the edge
				over WireGuard, so the home router has no port forwards. Behind the router are four zones:
				DMZ-cluster, DMZ-dev, MGMT and HOME. The router blocks new connections from either DMZ to
				HOME or MGMT.
			</desc>
			<defs>
				<marker
					id="arrow"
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

			<rect class="box" x="80" y="8" width="200" height="36" rx="6" />
			<text class="t" x="180" y="31">Visitors</text>
			<line class="ln" x1="180" y1="44" x2="180" y2="72" marker-end="url(#arrow)" />
			<text class="m" x="190" y="63" text-anchor="start">HTTPS</text>

			<rect class="box" x="40" y="76" width="280" height="104" rx="6" />
			<text class="t b" x="180" y="98">Edge VM · Hetzner</text>
			<text class="t" x="180" y="120">Traefik · Let's Encrypt TLS</text>
			<text class="t" x="180" y="140">CrowdSec · rate limits</text>
			<text class="t a" x="180" y="164">WireGuard server</text>

			<rect class="box" x="40" y="212" width="280" height="40" rx="6" />
			<text class="t" x="180" y="229">Home router: default drop,</text>
			<text class="t" x="180" y="245">no port forwards</text>

			<line class="tun" x1="92" y1="284" x2="92" y2="182" marker-end="url(#arrow)" />
			<text class="m a" x="100" y="200" text-anchor="start">WireGuard, dialled out</text>

			<line class="ln" x1="180" y1="252" x2="180" y2="270" />
			<line class="ln" x1="92" y1="270" x2="267" y2="270" />
			<line class="ln" x1="267" y1="270" x2="267" y2="284" />

			<rect class="box hi" x="10" y="284" width="165" height="88" rx="6" />
			<text class="t b" x="92" y="306">DMZ-cluster</text>
			<text class="t" x="92" y="328">k3s · Flux · apps</text>
			<text class="t" x="92" y="348">public entrypoint</text>

			<rect class="box" x="185" y="284" width="165" height="88" rx="6" />
			<text class="t b" x="267" y="306">DMZ-dev</text>
			<text class="t" x="267" y="328">dev box · coding tools</text>
			<text class="t" x="267" y="348">read-only cluster view</text>

			<rect class="box" x="10" y="384" width="165" height="88" rx="6" />
			<text class="t b" x="92" y="406">MGMT</text>
			<text class="t" x="92" y="428">Proxmox host</text>
			<text class="t" x="92" y="448">infra runner</text>

			<rect class="box" x="185" y="384" width="165" height="88" rx="6" />
			<text class="t b" x="267" y="406">HOME</text>
			<text class="t" x="267" y="428">my PC (admin)</text>
			<text class="t" x="267" y="448">phones, Wi-Fi</text>
		</svg>
		<figcaption>
			Public traffic reaches cluster apps through a WireGuard tunnel the cluster opens to the edge.
			The firewall blocks new connections from either DMZ to HOME or MGMT. That limits where a
			compromised workload can connect next.
		</figcaption>
	</figure>

	<ul>
		<li>
			<strong>A new app starts out LAN-only.</strong> To publish it, I add the public entrypoint annotation
			to its ingress and put the manifest path on an allowlist. CI flags a public entrypoint in any unlisted
			manifest.
		</li>
		<li>
			<strong>Pods need explicit rules to communicate.</strong> Every app namespace starts with a default-deny
			NetworkPolicy for incoming and outgoing connections. An allow rule lets pods look up names through
			cluster DNS.
		</li>
		<li>
			<strong>The edge is replaceable.</strong> Only the VM and its firewall are provider-specific Terraform;
			everything on it is Ansible, and DNS is separate.
		</li>
		<li>
			<strong>This site is served by the edge VM itself</strong>, so it stays up when the homelab is
			down.
		</li>
	</ul>
</section>

<section aria-labelledby="delivery">
	<h2 id="delivery">From a commit to production</h2>
	<figure>
		<svg viewBox="0 0 360 400" role="img" aria-labelledby="delivery-t delivery-d">
			<title id="delivery-t">From a commit to production</title>
			<desc id="delivery-d">
				Work starts on a topic branch. A merge request runs checks, and I review it. After I merge
				to main, Flux pulls main into the cluster, and a protected infra runner deploys the edge
				VM's software only when I start the job.
			</desc>

			<rect class="box" x="60" y="8" width="240" height="40" rx="6" />
			<text class="t" x="180" y="33">Topic branch</text>
			<line class="ln" x1="180" y1="48" x2="180" y2="70" marker-end="url(#arrow)" />

			<rect class="box" x="60" y="74" width="240" height="58" rx="6" />
			<text class="t b" x="180" y="97">Merge request</text>
			<text class="t" x="180" y="118">checks · review</text>
			<line class="ln" x1="180" y1="132" x2="180" y2="154" marker-end="url(#arrow)" />

			<rect class="box hi" x="60" y="158" width="240" height="40" rx="6" />
			<text class="t b" x="180" y="183">I merge to main</text>

			<line class="ln" x1="180" y1="198" x2="180" y2="212" />
			<line class="ln" x1="92" y1="212" x2="267" y2="212" />
			<line class="ln" x1="92" y1="212" x2="92" y2="230" marker-end="url(#arrow)" />
			<line class="ln" x1="267" y1="212" x2="267" y2="230" marker-end="url(#arrow)" />

			<rect class="box" x="10" y="234" width="165" height="78" rx="6" />
			<text class="t b" x="92" y="257">Flux</text>
			<text class="t" x="92" y="278">pulls main into</text>
			<text class="t" x="92" y="297">the cluster</text>

			<rect class="box" x="185" y="234" width="165" height="78" rx="6" />
			<text class="t b" x="267" y="257">Infra runner</text>
			<text class="t" x="267" y="278">deploys the edge</text>
			<text class="t" x="267" y="297">when I start it</text>

			<line class="ln" x1="92" y1="312" x2="92" y2="336" marker-end="url(#arrow)" />
			<line class="ln" x1="267" y1="312" x2="267" y2="336" marker-end="url(#arrow)" />

			<rect class="box" x="10" y="340" width="165" height="40" rx="6" />
			<text class="t" x="92" y="365">k3s apps</text>
			<rect class="box" x="185" y="340" width="165" height="40" rx="6" />
			<text class="t" x="267" y="365">edge VM software</text>
		</svg>
		<figcaption>
			Branch pipelines only build and check. Flux applies merged cluster changes, and the edge
			software deploys only from a protected job on <code>main</code> that I start. Applied by hand, from
			runbooks: the router, the switch, Proxmox and, for now, the Terraform for the edge VM, its firewall
			and DNS.
		</figcaption>
	</figure>
</section>

<section aria-labelledby="privilege">
	<h2 id="privilege">How changes reach production</h2>
	<p>
		I designed the lab around a failure I want to contain: a compromised dev box, a leaked token, or
		an automated tool that gets something wrong. Whatever writes the code, me, a script or a coding
		assistant like Claude Code or Codex, its credentials only let it propose a change. Getting that
		change into production requires my review and a separate deployment identity.
	</p>
	<ul>
		<li>
			<strong>The dev box can propose changes.</strong> From it, I and the tools I run can push a
			topic branch and open a merge request. The cluster is visible only through
			<a href={sourceTree('apps/agentview')} rel="external noopener">AgentView</a>, a read-only view
			filtered by a policy in git, and a shell guard blocks commands that would leak a token or
			touch production. Cloud, DNS and router credentials never reach that box.
		</li>
		<li>
			<strong>I decide what reaches <code>main</code>.</strong> From my admin PC, I review the diff and
			CI results before merging. I also handle router and Proxmox changes through their runbooks.
		</li>
		<li>
			<strong>Flux deploys reviewed cluster changes.</strong> Its Git key grants read-only access to
			the repository. Flux uses a separate Kubernetes identity to apply manifests from
			<code>main</code> inside the cluster.
		</li>
		<li>
			<strong>Infrastructure changes need a separate approval.</strong> The protected runner on the
			management network deploys the edge VM's software from <code>main</code>, only when I start
			the job. The cloud and DNS credentials stay off the dev box: for now I apply the Terraform for
			the VM, its firewall and DNS from my admin PC, and moving it onto the protected runner is
			next.
		</li>
	</ul>
</section>

<section aria-labelledby="security">
	<h2 id="security">What gets checked before a merge</h2>
	<ul>
		<li>
			<strong>Exposed credentials.</strong> I encrypt cluster secrets with SOPS and age. A pre-commit
			hook and CI check cluster manifests for plaintext secret values. Gitleaks also scans Git history
			for credentials that a later commit may have removed.
		</li>
		<li>
			<strong>Broken manifests.</strong> CI renders the Helm charts and checks the resulting Kubernetes
			manifests against their schemas. A template that fails to render or produces an invalid field shows
			up in the merge request.
		</li>
		<li>
			<strong>Errors in infrastructure code.</strong> CI checks shell scripts for mistakes such as unsafe
			quoting, lints YAML and Ansible playbooks, and checks Terraform configuration.
		</li>
		<li>
			<strong>Untested or moving images.</strong> CI builds each image from the commit and runs the
			site's image in a smoke test. Production runs a tag pinned in git, never a moving
			<code>latest</code>.
		</li>
	</ul>
	<p>
		Every manifest, chart and check described here is in the
		<a href={sourceTree()} rel="external noopener">public repository ↗</a>.
		{#each extraPages as p (p.path)}
			<a href={resolve(p.path)}>See my {p.name.toUpperCase()} →</a>
		{/each}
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
		color: var(--muted);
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

	code {
		color: var(--accent);
	}
</style>
