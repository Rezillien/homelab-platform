# AgentView

The agent's read-only, policy-filtered view of the cluster: a Kubernetes
operator that is also an MCP server. Design and decisions (D1–D10):
[`docs/agentview.md`](../../docs/agentview.md).

| Path | What |
|---|---|
| `api/v1alpha1/` | the `AgentViewPolicy` API: types, kubebuilder markers, CEL rules |
| `config/crd/bases/` | the CRD, **generated** by `make manifests` (don't edit) |
| `config/rbac/role.yaml` | the operator's own ClusterRole, **generated** from the `+kubebuilder:rbac` markers |
| `config/samples/` | the demo policy for kind |
| `internal/testenv/` | envtest: a real kube-apiserver and etcd for tests |
| `internal/policy/` | the policy engine: authorization, hard floor, safe views, scrubbing |
| `internal/controller/` | the reconciler: validation, `Ignored`, `PolicyWithinRBAC` |
| `internal/mcpserver/` | the MCP server: TokenReview, tools, limits, audit |
| `Dockerfile` | the image (distroless, uid 65532), built by CI |
| `../../platform/charts/agentview/`, `../../platform/clusters/homelab/apps/agentview/` | the chart and the release |
| `cmd/main.go` | the manager that runs both |

## Working on it

```bash
make test                               # generate, manifests, all tests with envtest (-race)
make test ARGS="-run TestInvalid -v ./api/..."
go test ./...                           # without envtest: those packages are skipped
```

The first `make test` installs controller-gen and setup-envtest into
`./bin` and downloads kube-apiserver and etcd 1.37 once. CI's Go job sets `KUBEBUILDER_ASSETS` with `make -s envtest`, so the
envtest packages run there.

Go ≥ 1.26 (k8s.io v0.37, controller-runtime v0.25).

## Demo in kind

Run it yourself: `kind create cluster` switches your kubectl context, and
agent sessions don't change kubeconfigs. Everything stays on your machine.

```bash
cd apps/agentview
make kind install                 # cluster "agentview", context kind-agentview, the CRD
kubectl create namespace agentview
kubectl -n agentview create serviceaccount agentview-client
kubectl -n agentview create secret generic agentview-client-binding   # no data: tokens bind to it
kubectl apply -f config/samples/agent-default.yaml
make run ARGS="-mcp-bind-address 127.0.0.1:8080"      # runs as your kind admin, so RBAC allows all

# second terminal: a 1-hour token for the agentview audience, bound to the Secret
TOKEN=$(kubectl -n agentview create token agentview-client --audience agentview \
  --bound-object-kind Secret --bound-object-name agentview-client-binding --duration 1h)
claude mcp add --transport http agentview-kind http://127.0.0.1:8080/mcp \
  --header "Authorization: Bearer $TOKEN"
```

Then ask Claude Code: "use agentview: what may you see? Anything unhealthy in
kube-system?" Things to try:
- `kubectl get avp`: `Ready`, `Within RBAC`. Create a second policy and see `Ignored`.
- Ask for Secrets: `kind_not_allowed`. Ask for logs in `default`: `logs_not_allowed`.
- `kubectl delete secret -n agentview agentview-client-binding`: within about
  10 s every call is 401. `kubectl delete avp agent-default`: every call is
  `policy_unavailable`.
- The audit: the `make run` terminal, one JSON line per call.

Clean up: `claude mcp remove agentview-kind`, `kind delete cluster --name agentview`,
`kubectl config use-context <your usual context>`.
