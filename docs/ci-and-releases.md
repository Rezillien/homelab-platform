# CI and releases

Two workflows in [`.github/workflows/`](../.github/workflows/).

## CI: every pull request

| Job | What |
|---|---|
| Go | build, vet and race tests for each module (AgentView's controller tests run against a real API server with envtest) |
| Web | the GPS map (type check, build, tests) and the site (svelte-check, ESLint, build) |
| Helm | `helm lint`, then `helm template` piped into `kubeconform -strict`, once per chart and `ci/*-values.yaml` |
| Flux tree | `kubectl kustomize` of every directory Flux applies |
| Lint | yamllint and shellcheck |
| Guard rails | the shell-guard tests, the public-ingress allowlist, the plaintext-secret check, the scripts the charts ship |
| Secrets | gitleaks over the whole history |
| Images | the four published images built once for amd64, not pushed |

## Release: every merge to `main`

```mermaid
flowchart LR
    CI["CI again"] --> V["next version<br/>from the last tag"]
    V --> B["build per image × arch<br/>native amd64 and arm64 runners"]
    B --> M["one multi-arch tag<br/>per image"]
    M --> R["tag, release,<br/>charts to GHCR"]
```

- **Version.** The last `vX.Y.Z` tag, bumped by the merged pull request's
  label: `semver:major`, `semver:patch`, or minor without one. The first
  release is `v0.1.0`
  ([`next-version.sh`](../.github/scripts/next-version.sh)).
- **Images** for `gps-tracker-server`, `gps-tracker-frontend`, `infinimap`
  and `agentview`. Each architecture builds on its own native runner and
  pushes by digest; one job per image then joins the digests under
  `vX.Y.Z`, `X.Y.Z` and `latest`. SBOM and provenance attestations are
  attached, and the build cache is kept per image and architecture.
- **Charts** are packaged at the release version, attached to the release
  and pushed to `oci://ghcr.io/rezillien/homelab-platform/charts`.
- **The release** gets the charts, a GPS tracker bundle (compose file
  pinned to the version, broker config, Makefile), notes listing what
  changed by area, and the image digests. The tag is created last, so a
  failed build leaves no tag behind.
- **One at a time.** Release runs queue; when several merges land during a
  release, the newest waits and the ones in between are folded into it. A
  commit that already has a tag isn't released again, and a manual run
  releases only `main`.
- **First release.** New GHCR packages start private: the owner makes each
  one public once (package settings), then anonymous pulls work.

## Security of the workflows

- Every action is pinned to a commit SHA, with the version in a comment.
- The default token is read-only; each job asks for what it needs
  (`packages: write` to push images, `contents: write` only for the job
  that tags).
- Checkouts don't keep credentials (`persist-credentials: false`).
- Pull requests from forks build and check, but push nothing.

## Not here

The private repository has its own pipeline: the images the cluster runs
come from its registry, tagged by their source. These releases are for
anyone who wants to run the apps; the cluster never pulls from them.
