package policy

import (
	"sort"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Safe views (D4): for each kind, the fields the agent gets. Everything
// else is dropped, so a field Kubernetes adds later can't leak by
// surprise. A kind without a view here isn't served at all, whatever the
// policy lists. docs/agentview.md has the same table in prose.

type view struct {
	paths []string
	// podSpec is where a pod spec sits ("spec" in a Pod); its containers
	// get envNames and envFromNames: the names, never the values.
	podSpec string
	// dataKeys: return a ConfigMap's data keys, not its values.
	dataKeys bool
}

// metadata is in every view. ownerReferences are filtered later: only
// owners the policy shows (D6).
var metadata = []string{
	"metadata.name", "metadata.namespace", "metadata.labels",
	"metadata.creationTimestamp", "metadata.deletionTimestamp",
	"metadata.ownerReferences[*].apiVersion", "metadata.ownerReferences[*].kind", "metadata.ownerReferences[*].name",
}

// conditions with their messages (cut and scrubbed by stripFloor).
func conditions(prefix string) []string {
	return each(prefix+".conditions[*]", "type", "status", "reason", "message", "lastTransitionTime")
}

func each(prefix string, fields ...string) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = prefix + "." + f
	}
	return out
}

func join(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// containers: name, image, resources, ports; env handled by podSpec.
func containers(spec string) []string {
	var out []string
	for _, list := range []string{"containers", "initContainers"} {
		c := spec + "." + list + "[*]"
		out = append(out, each(c, "name", "image", "resources.requests", "resources.limits",
			"ports[*].name", "ports[*].containerPort", "ports[*].protocol")...)
	}
	return append(out,
		spec+".serviceAccountName", spec+".nodeName",
		spec+".volumes[*].name", spec+".volumes[*].configMap.name",
		spec+".volumes[*].secret.secretName", spec+".volumes[*].persistentVolumeClaim.claimName")
}

func containerStatuses(status string) []string {
	var out []string
	for _, list := range []string{"containerStatuses", "initContainerStatuses"} {
		out = append(out, each(status+"."+list+"[*]", "name", "ready", "restartCount", "image",
			"state.waiting.reason", "state.running.startedAt",
			"state.terminated.reason", "state.terminated.exitCode",
			"lastState.waiting.reason", "lastState.terminated.reason",
			"lastState.terminated.exitCode", "lastState.terminated.finishedAt")...)
	}
	return out
}

var workloadStatus = join(
	each("status", "replicas", "readyReplicas", "availableReplicas", "updatedReplicas",
		"unavailableReplicas", "currentReplicas", "observedGeneration",
		"currentNumberScheduled", "desiredNumberScheduled", "numberReady", "numberUnavailable"),
	conditions("status"))

const (
	flux        = "toolkit.fluxcd.io"
	fluxHelm    = "helm." + flux
	fluxKustom  = "kustomize." + flux
	fluxSource  = "source." + flux
	certManager = "cert-manager.io"
)

var fluxSourceView = view{paths: join(
	each("spec", "suspend", "interval", "ref.branch", "ref.tag", "ref.semver", "chart", "version"),
	each("status", "artifact.revision", "observedGeneration"), conditions("status"))}

var views = map[schema.GroupKind]view{
	{Kind: "Pod"}: {podSpec: "spec", paths: join(containers("spec"),
		each("status", "phase", "podIP", "startTime", "qosClass"),
		each("status.conditions[*]", "type", "status", "reason"),
		containerStatuses("status"))},
	{Group: "apps", Kind: "Deployment"}: {podSpec: "spec.template.spec", paths: join(
		each("spec", "replicas", "selector.matchLabels", "strategy.type", "paused", "template.metadata.labels"),
		containers("spec.template.spec"), workloadStatus)},
	{Group: "apps", Kind: "StatefulSet"}: {podSpec: "spec.template.spec", paths: join(
		each("spec", "replicas", "selector.matchLabels", "serviceName", "updateStrategy.type", "template.metadata.labels"),
		containers("spec.template.spec"), workloadStatus)},
	{Group: "apps", Kind: "DaemonSet"}: {podSpec: "spec.template.spec", paths: join(
		each("spec", "selector.matchLabels", "updateStrategy.type", "template.metadata.labels"),
		containers("spec.template.spec"), workloadStatus)},
	{Group: "apps", Kind: "ReplicaSet"}: {podSpec: "spec.template.spec", paths: join(
		each("spec", "replicas", "selector.matchLabels"), containers("spec.template.spec"), workloadStatus)},
	{Group: "batch", Kind: "Job"}: {podSpec: "spec.template.spec", paths: join(
		each("spec", "completions", "parallelism", "backoffLimit", "suspend"),
		containers("spec.template.spec"),
		each("status", "active", "succeeded", "failed", "startTime", "completionTime"), conditions("status"))},
	{Group: "batch", Kind: "CronJob"}: {podSpec: "spec.jobTemplate.spec.template.spec", paths: join(
		each("spec", "schedule", "suspend", "concurrencyPolicy"),
		containers("spec.jobTemplate.spec.template.spec"),
		each("status", "lastScheduleTime", "lastSuccessfulTime", "active[*].name"))},
	{Kind: "Service"}: {paths: join(
		each("spec", "type", "clusterIP", "selector"),
		each("spec.ports[*]", "name", "port", "targetPort", "protocol", "nodePort"))},
	{Group: "networking.k8s.io", Kind: "Ingress"}: {paths: join(
		each("spec", "ingressClassName", "rules[*].host", "tls[*].hosts"),
		each("spec.rules[*].http.paths[*]", "path", "pathType",
			"backend.service.name", "backend.service.port.number", "backend.service.port.name"))},
	{Kind: "ConfigMap"}: {dataKeys: true, paths: []string{"immutable"}},
	{Kind: "PersistentVolumeClaim"}: {paths: join(
		each("spec", "accessModes", "storageClassName", "resources.requests", "volumeName"),
		each("status", "phase", "capacity"))},
	{Kind: "PersistentVolume"}: {paths: join(
		each("spec", "capacity", "accessModes", "storageClassName", "persistentVolumeReclaimPolicy",
			"claimRef.namespace", "claimRef.name"),
		each("status", "phase"))},
	{Group: "storage.k8s.io", Kind: "StorageClass"}: {paths: []string{
		"provisioner", "reclaimPolicy", "volumeBindingMode", "allowVolumeExpansion"}},
	{Kind: "Event"}: {paths: join(
		[]string{"type", "reason", "message", "count", "firstTimestamp", "lastTimestamp", "eventTime",
			"series.count", "reportingComponent", "source.component"},
		each("involvedObject", "apiVersion", "kind", "namespace", "name"))},
	{Kind: "Node"}: {paths: join(
		each("spec", "unschedulable", "taints[*].key", "taints[*].value", "taints[*].effect"),
		each("status", "capacity", "allocatable"),
		each("status.nodeInfo", "kubeletVersion", "osImage", "kernelVersion", "containerRuntimeVersion", "architecture"),
		conditions("status"))},
	{Kind: "Namespace"}: {paths: []string{"status.phase"}},

	{Group: fluxHelm, Kind: "HelmRelease"}: {paths: join(
		each("spec", "suspend", "chart.spec.chart", "chart.spec.version",
			"chart.spec.sourceRef.kind", "chart.spec.sourceRef.name", "chartRef.kind", "chartRef.name"),
		each("status", "lastAttemptedRevision", "observedGeneration",
			"history[*].chartName", "history[*].chartVersion", "history[*].status"),
		conditions("status"))},
	{Group: fluxKustom, Kind: "Kustomization"}: {paths: join(
		each("spec", "suspend", "path", "prune", "sourceRef.kind", "sourceRef.name"),
		each("status", "lastAppliedRevision", "lastAttemptedRevision", "observedGeneration"),
		conditions("status"))},
	// No URLs: they can carry user:password, and the agent doesn't need them.
	{Group: fluxSource, Kind: "GitRepository"}:  fluxSourceView,
	{Group: fluxSource, Kind: "HelmRepository"}: fluxSourceView,
	{Group: fluxSource, Kind: "OCIRepository"}:  fluxSourceView,

	{Group: certManager, Kind: "Certificate"}: {paths: join(
		each("spec", "dnsNames", "secretName", "issuerRef.kind", "issuerRef.name"),
		each("status", "notBefore", "notAfter", "renewalTime"), conditions("status"))},
	{Group: certManager, Kind: "CertificateRequest"}: {paths: join(
		each("spec", "issuerRef.kind", "issuerRef.name"), conditions("status"))},
	{Group: certManager, Kind: "Issuer"}:        {paths: conditions("status")},
	{Group: certManager, Kind: "ClusterIssuer"}: {paths: conditions("status")},
}

// HasView reports whether the code has a safe view for gk.
func HasView(gk schema.GroupKind) bool {
	_, ok := views[gk]
	return ok
}

// project builds gk's safe view of obj (an object's unstructured content).
func project(gk schema.GroupKind, obj map[string]any) map[string]any {
	v := views[gk]
	out := map[string]any{}
	for _, p := range join(metadata, v.paths) {
		copyPath(obj, out, split(p))
	}
	if v.podSpec != "" {
		envNames(obj, out, split(v.podSpec))
	}
	if v.dataKeys {
		var keys []string
		for _, field := range []string{"data", "binaryData"} {
			if m, ok := obj[field].(map[string]any); ok {
				for k := range m {
					keys = append(keys, k)
				}
			}
		}
		if len(keys) > 0 {
			sort.Strings(keys)
			out["dataKeys"] = toAny(keys)
		}
	}
	return out
}

// envNames adds, to each container in out's pod spec, the names of its env
// variables and of the ConfigMaps and Secrets it imports: never values.
func envNames(obj, out map[string]any, spec []string) {
	src, dst := mapAt(obj, spec), mapAt(out, spec)
	if src == nil || dst == nil {
		return
	}
	for _, list := range []string{"containers", "initContainers"} {
		sl, _ := src[list].([]any)
		dl, _ := dst[list].([]any)
		for i := range min(len(sl), len(dl)) {
			sc, _ := sl[i].(map[string]any)
			dc, _ := dl[i].(map[string]any)
			if sc == nil || dc == nil {
				continue
			}
			var names, from []string
			for _, e := range asList(sc["env"]) {
				if n, ok := e["name"].(string); ok {
					names = append(names, n)
				}
			}
			for _, e := range asList(sc["envFrom"]) {
				for _, ref := range []string{"configMapRef", "secretRef"} {
					if r, ok := e[ref].(map[string]any); ok {
						if n, ok := r["name"].(string); ok {
							from = append(from, ref+"/"+n)
						}
					}
				}
			}
			if names != nil {
				dc["envNames"] = toAny(names)
			}
			if from != nil {
				dc["envFromNames"] = toAny(from)
			}
		}
	}
}

func mapAt(m map[string]any, segs []string) map[string]any {
	for _, s := range segs {
		next, ok := m[s].(map[string]any)
		if !ok {
			return nil
		}
		m = next
	}
	return m
}

func asList(v any) []map[string]any {
	items, _ := v.([]any)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
