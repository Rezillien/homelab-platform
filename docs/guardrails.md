# Guard rails

The platform is built around one failure it should contain: **something
that writes code goes wrong.** A compromised dev box, a leaked token, a
script with a bug, or a coding assistant that misreads a task. Whatever it
is, it may propose a change; it may not apply one.

## Who can change what

| Actor | Can | Can't |
|---|---|---|
| Dev box (me, scripts, coding assistants) | push a topic branch, open a merge request, run workloads in its own `dev` namespace, read the cluster through AgentView | push to `main`, deploy, read Secrets, reach the router, the hypervisor, the cloud or DNS |
| Me, from the admin PC | review and merge; apply router, switch and hypervisor changes by hand | |
| Flux | pull `main` read-only and apply it in the cluster | write to git |
| Protected infra runner | deploy the edge VM's software from `main`, when I start the job | run on a branch |
| CI | build, check, push images | change the cluster |

So the dev box's credentials, if stolen, can open a merge request and
nothing else.

## What enforces it

- **Branch protection.** `main` takes merge requests only, and only I merge.
- **Kubernetes RBAC.** The dev box's identity has its own Role: workloads in
  `dev`, a few reads elsewhere, no Secrets, no RBAC, and Flux objects
  read-only. That last one matters: Flux applies what it's given with
  cluster-wide rights, so whoever can create a Flux object can deploy
  anything. The built-in `admin` role would have allowed it.
- **[AgentView](agentview.md)** replaces direct reads with a view filtered
  by a policy in git.
- **A shell guard for coding assistants.**
  [`.claude/hooks/guard-bash.py`](../.claude/hooks/guard-bash.py) runs before
  every shell command the assistant wants to run. It blocks:
  - commands that would print or leak a token, or put one in a URL;
  - pushing to `main`, and skipping the git hooks;
  - `kubectl`/`helm`/`flux` changes outside `dev`, and reading Secret values;
  - connections to the management zone or the router;
  - `sudo` on a node beyond read-only diagnostics;
  - `terraform apply` and `ansible-playbook` without `--check`.

  A false positive costs a rephrase; a miss costs a token rotation. It has
  its own tests ([`guard-bash_test.py`](../.claude/hooks/guard-bash_test.py)),
  and it is a first line, not the boundary: RBAC is.
- **No plaintext secrets.** Secrets are sops-encrypted; a pre-commit hook
  ([`.githooks/pre-commit`](../.githooks/pre-commit)) and CI reject a
  plaintext value, and gitleaks scans every change. If one leaks anyway:
  rotate first, purge second.
- **Public on purpose only.** A new app is LAN-only. Publishing it takes a
  namespace label, an ingress annotation *and* an allowlist entry
  ([`scripts/check-public-ingress.sh`](../scripts/check-public-ingress.sh)).

## How the work is run

The same rules are written down for people and for coding assistants:
[`AGENTS.md`](../AGENTS.md) (read by Codex and others) and
[`CLAUDE.md`](../CLAUDE.md) point to a few process skills in
[`.claude/skills/`](../.claude/skills/):

- **branch-workflow**: one topic branch per change, a merge request as soon
  as it's checked, never a merge by the tool;
- **task-runner**: how a task is picked, checked against its dependencies,
  worked and reported;
- **grill-me**: a structured interview that settles every open decision
  before any code is written.

A second assistant reviews designs and risky changes, so no single model
both writes and approves.
