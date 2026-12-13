# AgentView

A Kubernetes operator that is also an MCP server. It gives an AI coding
tool a **read-only view of a cluster**, and every answer passes through a
policy kept in git. Code: [`apps/agentview/`](../apps/agentview/); chart:
[`platform/charts/agentview/`](../platform/charts/agentview/).

## Why

Plain RBAC can't filter by label, hide fields (env values, ConfigMap data,
`last-applied-configuration`), cap or scrub logs, summarise ("3 pods
CrashLooping: OOMKilled") instead of dumping YAML, or log what was asked.
So a tool's view of a cluster is either too narrow (whole namespaces left
out because some objects in them are sensitive) or too wide (anything
readable is readable in full).

## How a call is served

```
coding tool ── MCP over HTTPS ──► agentview (one binary)
  Bearer: audience-bound token     0. coarse rate limit, before any work
                                   1. TokenReview: audience "agentview",
                                      exactly the client ServiceAccount?
                                   2. read the policy (live, every call)
                                   3. authorize: namespace, kind, labels
                                   4. read from the API with its own SA ──► kube-apiserver
                                   5. authorize each object again, build   (RBAC = the ceiling)
                                      the safe view, scrub, cap
                                   6. audit line, return
```

Two layers, both in git: the server's **RBAC is the ceiling** (read-only,
per namespace), and **one `AgentViewPolicy` is the filter** (namespaces,
kinds, a label selector, extra fields, logs). The ceiling stops what a bug
in the filter would let through; the filter does what RBAC can't express.

## Design choices

- **Audience-bound client token.** The API server rejects it (wrong
  audience), so it's useless as a kubeconfig. Tokens are bound to a Secret
  with no data: deleting it revokes every token minted for it.
- **One policy name** is served, read on every call, failing closed. Any
  other policy is marked `Ignored`, so deleting the policy is a real
  revoke, not a switch to the next one.
- **Deny by default** for kinds and fields. Each kind has a safe view
  defined in code; a kind without one isn't served. `expose` adds scalar
  leaves only, so exposing a parent can't bring env values back.
- **A hard floor no policy can open:** Secrets, service account tokens,
  `exec`, `attach`, `portforward`, proxies, every `env[].value`, container
  termination messages. A last pass removes floor fields from every
  response.
- **One authorization rule for every tool.** Events, counts, owner
  references and logs are returned only for visible objects, and a hidden
  object gives the same answer as a missing one.
- **No cache of workloads.** Reads go straight to the API with `get` and
  `list` only, so the server needs no cluster-wide `watch`.
- The reconciler checks its own rights with SelfSubjectAccessReview and
  reports them as a `PolicyWithinRBAC` condition. It never creates RBAC.

## Tools

All are read-only (`readOnlyHint: true`).

| Tool | Returns |
|---|---|
| `whoami_policy` | the subject, the namespaces, kinds and logs grant |
| `list_resources` | safe views, at most 200 |
| `get_resource` | one safe view, or "not found" (also for hidden objects) |
| `get_events` | events about visible objects, newest first |
| `get_logs` | scrubbed lines: JWTs, bearer tokens, `password=`-style values, PEM blocks and public IPs become `[REDACTED]` |
| `summarize_namespace` | counts per kind and unhealthy workloads |

Limits: a global rate limit before authentication, then per caller; four
calls at once; a 10 s deadline per call; responses capped at 512 KiB.
Errors are stable codes with a correlation ID; raw API errors stay in the
server log. Condition and event messages are returned as data fields, and
the client treats them as untrusted.

## The API

```yaml
apiVersion: agentview.homelab.dev/v1alpha1
kind: AgentViewPolicy
metadata:
  name: agent-default
spec:
  subject: { namespace: agentview, name: agentview-client }
  namespaces: [dev, gps-tracker, ai, infinimap, flux-system]
  resources:
    - { group: "", kinds: [Pod, Service, Event, ConfigMap] }
    - { group: apps, kinds: [Deployment, StatefulSet] }
    - { group: helm.toolkit.fluxcd.io, kinds: [HelmRelease] }
  labelSelector: {}
  expose:
    - { group: helm.toolkit.fluxcd.io, kind: HelmRelease, paths: [spec.interval] }
  logs: { namespaces: [dev], maxLines: 200, maxBytes: 65536 }
```

CEL validation in the CRD rejects a `Secret` kind, wildcard or `env` paths
in `expose`, and log limits above the hard maximums; the server checks the
same again.
