# AgentView (docs/agentview.md). Every target is idempotent; tools land in ./bin.
#   make test        unit + envtest tests (downloads kube-apiserver/etcd once)
#                    narrow it: make test ARGS="-run TestInvalid -v ./api/..."
#   make manifests   the CRD and config/rbac/role.yaml from the kubebuilder markers
#   make generate    DeepCopy methods from the API types
#   make envtest     print the envtest binaries dir (CI exports it as KUBEBUILDER_ASSETS)
#   make kind        a kind cluster, then: make install run
# Pattern from refresh-lab/labs/operator (the vault branch).
SHELL := /usr/bin/env bash
BIN := $(CURDIR)/bin
CONTROLLER_GEN := $(BIN)/controller-gen
SETUP_ENVTEST := $(BIN)/setup-envtest
CONTROLLER_TOOLS_VERSION ?= v0.23.0
ENVTEST_VERSION ?= v0.25.3
ENVTEST_K8S_VERSION ?= 1.37.0
KIND_CLUSTER ?= agentview
# podman or docker: make kind CONTAINER_TOOL=docker
CONTAINER_TOOL ?= podman
export KIND_EXPERIMENTAL_PROVIDER ?= $(CONTAINER_TOOL)

.PHONY: all
all: generate manifests test

$(CONTROLLER_GEN):
	GOBIN=$(BIN) go install sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_TOOLS_VERSION)

$(SETUP_ENVTEST):
	GOBIN=$(BIN) go install sigs.k8s.io/controller-runtime/tools/setup-envtest@$(ENVTEST_VERSION)

.PHONY: generate
generate: $(CONTROLLER_GEN) ## DeepCopy methods (zz_generated.deepcopy.go)
	$(CONTROLLER_GEN) object:headerFile=hack/boilerplate.go.txt paths=./api/...

.PHONY: manifests
manifests: $(CONTROLLER_GEN) ## the CRD and the operator's own ClusterRole from the markers
	$(CONTROLLER_GEN) crd paths=./api/... output:crd:artifacts:config=config/crd/bases
	$(CONTROLLER_GEN) rbac:roleName=agentview paths=./internal/... output:rbac:artifacts:config=config/rbac
	cp config/crd/bases/agentview.homelab.dev_agentviewpolicies.yaml ../../platform/charts/agentview/crds/

.PHONY: envtest
envtest: $(SETUP_ENVTEST) ## print the envtest binaries dir (downloads on first use)
	@$(SETUP_ENVTEST) use $(ENVTEST_K8S_VERSION) --bin-dir $(BIN)/k8s -p path

.PHONY: test
test: generate manifests $(SETUP_ENVTEST) ## all tests, with the race detector
	KUBEBUILDER_ASSETS="$$($(SETUP_ENVTEST) use $(ENVTEST_K8S_VERSION) --bin-dir $(BIN)/k8s -p path)" go test -race -count=1 $(or $(ARGS),./...)

.PHONY: run
run: generate manifests ## run on your machine against the current kubectl context
	go run ./cmd $(ARGS)

.PHONY: kind
kind: ## create the kind cluster ($(CONTAINER_TOOL) provider)
	kind get clusters | grep -qx $(KIND_CLUSTER) || kind create cluster --name $(KIND_CLUSTER)

.PHONY: install
install: manifests ## install the CRD into the current cluster (kind only: production goes through Flux)
	kubectl apply -f config/crd/bases

.PHONY: uninstall
uninstall:
	kubectl delete --ignore-not-found -f config/crd/bases
