# Working in this repository

Instructions for coding assistants (Codex, Claude Code and others) and for
people. The same rules apply to both.

## Layout

| Path | What |
|---|---|
| `apps/<app>/` | one app each: source, Dockerfile, tests, README |
| `platform/charts/<chart>/` | Helm charts; `ci/*-values.yaml` is what CI renders with |
| `platform/clusters/homelab/` | what Flux applies: `infra/`, `infra-config/`, `ci/`, `apps/` |
| `docs/` | how it's built |
| `.github/` | CI and releases |

## Checks

CI runs on every pull request (`.github/workflows/ci.yml`): Go build, vet
and race tests per module, the web builds, `helm lint` and
`helm template | kubeconform -strict` per chart and values file,
`kubectl kustomize` of every Flux directory, yamllint, shellcheck, the
shell-guard tests, the public-ingress and plaintext-secret checks, and
gitleaks. Run the parts you touched before you push; each job's commands
can be run locally as written.

## Rules

- **Propose, don't apply.** Work on a topic branch and open a pull
  request; never push to `main`, never merge. Production changes only
  through git: Flux deploys merged changes. No `kubectl apply` or
  `helm install` outside the `dev` namespace.
- **No plaintext secrets**: passwords, tokens, private keys, WireGuard
  keys, public IPs. Secrets under `platform/clusters/` are
  `*.secret.yaml`, sops-encrypted. Enable the hook once per clone:
  `git config core.hooksPath .githooks`. If one leaks: rotate first, purge
  second.
- **Public on purpose only.** A new app is LAN-only. A public route needs
  the namespace label, the ingress annotation and an entry in
  `scripts/check-public-ingress.sh`.
- **Settle the design first.** For a change with open decisions (an API,
  a schema, anything public or in production), run the interview in
  `.claude/skills/grill-me/` before writing code.
- **A second opinion on risky changes.** A design or a change to the guard
  rails gets a review from a different assistant or a person before it
  merges.

## Process

The skills in `.claude/skills/` describe how work is done here, and any
tool can follow them:

- `branch-workflow/`: branches, commits and pull requests;
- `task-runner/`: picking, working and reporting a task;
- `grill-me/`: the design interview.

The shell guard (`.claude/hooks/guard-bash.py`) enforces the rules above
for Claude Code; its patterns and tests are plain Python, if another tool
wants the same.
