package policy

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	avv1 "agentview/api/v1alpha1"
)

// The tests are written as attacks: what would the agent, or anyone who can
// create objects it reads, try to get past the policy?

const agent = "system:serviceaccount:agentview:agentview-client"

// spec is the design doc's example policy (docs/agentview.md).
func spec() avv1.AgentViewPolicySpec {
	return avv1.AgentViewPolicySpec{
		Subject:    avv1.SubjectRef{Namespace: "agentview", Name: "agentview-client"},
		Namespaces: []string{"dev", "gps-tracker", "flux-system"},
		ClusterResources: []avv1.ResourceSet{
			{Group: "", Kinds: []string{"Node", "Namespace"}},
		},
		Resources: []avv1.ResourceSet{
			{Group: "", Kinds: []string{"Pod", "Service", "Event", "ConfigMap"}},
			{Group: "apps", Kinds: []string{"Deployment", "ReplicaSet"}},
			{Group: "helm.toolkit.fluxcd.io", Kinds: []string{"HelmRelease"}},
			{Group: "example.com", Kinds: []string{"Widget"}}, // listed, but no safe view in code
		},
		Expose: []avv1.ExposeRule{
			{Group: "helm.toolkit.fluxcd.io", Kind: "HelmRelease", Paths: []string{"spec.interval"}},
			{Group: "", Kind: "ConfigMap", Paths: []string{"data.logLevel"}},
			// Parents of env, which CEL and Compile can't see through: View must drop them.
			{Group: "apps", Kind: "Deployment", Paths: []string{"spec", "spec.template", "spec.template.spec.containers"}},
		},
		Logs: &avv1.LogsGrant{Namespaces: []string{"dev"}},
	}
}

func compile(t *testing.T, s avv1.AgentViewPolicySpec) *Compiled {
	t.Helper()
	c, err := Compile(&avv1.AgentViewPolicy{ObjectMeta: metav1.ObjectMeta{Name: "agent-default"}, Spec: s})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mod(f func(*avv1.AgentViewPolicySpec)) avv1.AgentViewPolicySpec {
	s := spec()
	f(&s)
	return s
}

// --- Compile: the CRD's rules again, for a cluster without them ---------------

func TestCompileRejects(t *testing.T) {
	for name, s := range map[string]avv1.AgentViewPolicySpec{
		"core Secret (CEL bypassed)":         mod(func(s *avv1.AgentViewPolicySpec) { s.Resources[0].Kinds = append(s.Resources[0].Kinds, "Secret") }),
		"Secrets, plural, cluster list":      mod(func(s *avv1.AgentViewPolicySpec) { s.ClusterResources[0].Kinds = []string{"Secrets"} }),
		"lowercase kind":                     mod(func(s *avv1.AgentViewPolicySpec) { s.Resources[0].Kinds = []string{"pod"} }),
		"no namespaces":                      mod(func(s *avv1.AgentViewPolicySpec) { s.Namespaces = nil; s.Logs = nil }),
		"bad namespace":                      mod(func(s *avv1.AgentViewPolicySpec) { s.Namespaces = append(s.Namespaces, "Bad_NS") }),
		"no subject":                         mod(func(s *avv1.AgentViewPolicySpec) { s.Subject = avv1.SubjectRef{} }),
		"expose env":                         mod(func(s *avv1.AgentViewPolicySpec) { s.Expose[0].Paths = []string{"spec.template.spec.env"} }),
		"expose annotations":                 mod(func(s *avv1.AgentViewPolicySpec) { s.Expose[0].Paths = []string{"metadata.annotations"} }),
		"expose managedFields":               mod(func(s *avv1.AgentViewPolicySpec) { s.Expose[0].Paths = []string{"metadata.managedFields"} }),
		"expose wildcard":                    mod(func(s *avv1.AgentViewPolicySpec) { s.Expose[0].Paths = []string{"spec.containers[*].image"} }),
		"logs outside namespaces":            mod(func(s *avv1.AgentViewPolicySpec) { s.Logs.Namespaces = []string{"kube-system"} }),
		"501 lines":                          mod(func(s *avv1.AgentViewPolicySpec) { s.Logs.MaxLines = 501 }),
		"tiny byte cap":                      mod(func(s *avv1.AgentViewPolicySpec) { s.Logs.MaxBytes = 10 }),
		"kind both namespaced and clusterly": mod(func(s *avv1.AgentViewPolicySpec) { s.ClusterResources[0].Kinds = []string{"Pod"} }),
		"bad selector": mod(func(s *avv1.AgentViewPolicySpec) {
			s.LabelSelector = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "app", Operator: "Nope"}}}
		}),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Compile(&avv1.AgentViewPolicy{Spec: s}); err == nil {
				t.Error("compiled")
			}
		})
	}
}

func TestServesExactlyTheSubject(t *testing.T) {
	c := compile(t, spec())
	if !c.Serves(agent) {
		t.Error("the subject isn't served")
	}
	for _, u := range []string{
		agent + "-2", "system:serviceaccount:agentview:agentview", "system:serviceaccounts:agentview",
		"system:serviceaccount:dev:dev-agent", "agentview-client", "", strings.ToUpper(agent),
	} {
		if c.Serves(u) {
			t.Errorf("served %q", u)
		}
	}
}

// --- ResolveKind: what the agent types ---------------------------------------

func TestResolveKindHardFloor(t *testing.T) {
	c := compile(t, spec())
	for _, k := range []string{"Secret", "secret", "secrets", "SECRETS", " Secret "} {
		for _, g := range []string{"", "core"} {
			if _, err := c.ResolveKind(g, k); !errors.Is(err, ErrHardFloor) {
				t.Errorf("group %q kind %q: err %v, want the hard floor", g, k, err)
			}
		}
	}
}

func TestResolveKind(t *testing.T) {
	c := compile(t, spec())
	for _, tt := range []struct {
		group, kind string
		want        schema.GroupKind
		err         error
	}{
		{"", "pods", schema.GroupKind{Kind: "Pod"}, nil},
		{"core", "Pod", schema.GroupKind{Kind: "Pod"}, nil},
		{"", "deployment", schema.GroupKind{Group: "apps", Kind: "Deployment"}, nil},
		{"apps", "Deployments", schema.GroupKind{Group: "apps", Kind: "Deployment"}, nil},
		{"", "helmreleases", schema.GroupKind{Group: "helm.toolkit.fluxcd.io", Kind: "HelmRelease"}, nil},
		{"apps", "Pod", schema.GroupKind{}, ErrKindNotAllowed},        // wrong group
		{"", "StatefulSet", schema.GroupKind{}, ErrKindNotAllowed},    // not in the policy
		{"", "ServiceAccount", schema.GroupKind{}, ErrKindNotAllowed}, // not in the policy
		{"example.com", "Widget", schema.GroupKind{}, ErrNoSafeView},  // listed, no view in code
		{"", "nodes", schema.GroupKind{Kind: "Node"}, nil},            // cluster-scoped
	} {
		k, err := c.ResolveKind(tt.group, tt.kind)
		if !errors.Is(err, tt.err) || k.GroupKind != tt.want {
			t.Errorf("%q/%q = %v, %v; want %v, %v", tt.group, tt.kind, k.GroupKind, err, tt.want, tt.err)
		}
	}
}

func TestResolveKindAmbiguous(t *testing.T) {
	// Two groups with a "Thing" that both have views (only in this test).
	a, b := schema.GroupKind{Group: "a.example.com", Kind: "Thing"}, schema.GroupKind{Group: "b.example.com", Kind: "Thing"}
	views[a], views[b] = view{}, view{}
	defer func() { delete(views, a); delete(views, b) }()
	c := compile(t, mod(func(s *avv1.AgentViewPolicySpec) {
		s.Resources = append(s.Resources, avv1.ResourceSet{Group: a.Group, Kinds: []string{"Thing"}}, avv1.ResourceSet{Group: b.Group, Kinds: []string{"Thing"}})
	}))
	if _, err := c.ResolveKind("", "Thing"); !errors.Is(err, ErrAmbiguousKind) {
		t.Errorf("err %v, want ambiguous", err)
	}
	if k, err := c.ResolveKind(a.Group, "things"); err != nil || k.GroupKind != a {
		t.Errorf("with a group: %v, %v", k, err)
	}
	// The same kind in core and another group: core wins without a group.
	c = compile(t, mod(func(s *avv1.AgentViewPolicySpec) {
		s.Resources = append(s.Resources, avv1.ResourceSet{Group: "events.k8s.io", Kinds: []string{"Event"}})
	}))
	if k, err := c.ResolveKind("", "events"); err != nil || k.Group != "" {
		t.Errorf("core Event: %v, %v", k, err)
	}
}

func TestKindPlurals(t *testing.T) {
	for kind, asked := range map[string]string{"NetworkPolicy": "networkpolicies", "Ingress": "ingresses", "Pod": "pod"} {
		if !kindMatches(kind, asked) {
			t.Errorf("%s doesn't match %s", kind, asked)
		}
	}
	if kindMatches("Pod", "podx") {
		t.Error("podx matched Pod")
	}
}

func TestRequestAllowed(t *testing.T) {
	c := compile(t, spec())
	pod, _ := c.ResolveKind("", "Pod")
	node, _ := c.ResolveKind("", "Node")
	for _, tt := range []struct {
		k  Kind
		ns string
		ok bool
	}{
		{pod, "dev", true}, {pod, "", true}, {pod, "kube-system", false},
		{node, "", true}, {node, "dev", false},
	} {
		if err := c.RequestAllowed(tt.k, tt.ns); (err == nil) != tt.ok {
			t.Errorf("%v in %q: %v", tt.k.GroupKind, tt.ns, err)
		}
	}
	if got := sorted(c.Namespaces()); strings.Join(got, ",") != "dev,flux-system,gps-tracker" {
		t.Errorf("namespaces = %v", got)
	}
}

// --- ObjectVisible: the one rule (D6) ----------------------------------------

func obj(ns string, lbls map[string]any) map[string]any {
	md := map[string]any{"name": "x", "namespace": ns}
	if lbls != nil {
		md["labels"] = lbls
	}
	return map[string]any{"metadata": md}
}

func event(ns string, involved map[string]any) map[string]any {
	e := obj(ns, nil)
	if involved != nil {
		e["involvedObject"] = involved
	}
	return e
}

func noLookup(t *testing.T) LabelLookup {
	return func(Kind, string, string) (map[string]string, bool) {
		t.Fatal("lookup called without a selector")
		return nil, false
	}
}

func lookup(found bool, lbls map[string]string) LabelLookup {
	return func(Kind, string, string) (map[string]string, bool) { return lbls, found }
}

func TestObjectVisible(t *testing.T) {
	c := compile(t, spec())
	pod, _ := c.ResolveKind("", "Pod")
	node, _ := c.ResolveKind("", "Node")
	ev, _ := c.ResolveKind("", "Event")
	podRef := func(ns string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Pod", "namespace": ns, "name": "p"}
	}
	for name, tt := range map[string]struct {
		k  Kind
		o  map[string]any
		ok bool
	}{
		"pod in an allowed namespace":  {pod, obj("dev", nil), true},
		"pod in another namespace":     {pod, obj("kube-system", nil), false},
		"pod without a namespace":      {pod, obj("", nil), false},
		"node: cluster-scoped":         {node, obj("", map[string]any{"any": "thing"}), true},
		"core Secret, forced":          {Kind{GroupKind: schema.GroupKind{Kind: "Secret"}, Namespaced: true}, obj("dev", nil), false},
		"Pod claimed cluster-scoped":   {Kind{GroupKind: pod.GroupKind, Namespaced: false}, obj("", nil), false},
		"kind not in the policy":       {Kind{GroupKind: schema.GroupKind{Group: "apps", Kind: "StatefulSet"}, Namespaced: true}, obj("dev", nil), false},
		"event about a visible pod":    {ev, event("dev", podRef("dev")), true},
		"event about a pod elsewhere":  {ev, event("dev", podRef("kube-system")), false},
		"event in a hidden namespace":  {ev, event("kube-system", podRef("kube-system")), false},
		"event about a Secret":         {ev, event("dev", map[string]any{"apiVersion": "v1", "kind": "Secret", "namespace": "dev", "name": "db"}), false},
		"event about a hidden kind":    {ev, event("dev", map[string]any{"apiVersion": "apps/v1", "kind": "StatefulSet", "namespace": "dev", "name": "s"}), false},
		"event about a Node":           {ev, event("dev", map[string]any{"apiVersion": "v1", "kind": "Node", "name": "control-1"}), true},
		"event without involvedObject": {ev, event("dev", nil), false},
		"event with a bad apiVersion":  {ev, event("dev", map[string]any{"apiVersion": "a/b/c", "kind": "Pod", "namespace": "dev", "name": "p"}), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := c.ObjectVisible(tt.k, tt.o, noLookup(t)); got != tt.ok {
				t.Errorf("visible = %v, want %v", got, tt.ok)
			}
		})
	}
}

func TestObjectVisibleWithSelector(t *testing.T) {
	c := compile(t, mod(func(s *avv1.AgentViewPolicySpec) {
		s.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": "gps"}}
	}))
	pod, _ := c.ResolveKind("", "Pod")
	ev, _ := c.ResolveKind("", "Event")
	node, _ := c.ResolveKind("", "Node")
	ref := map[string]any{"apiVersion": "v1", "kind": "Pod", "namespace": "dev", "name": "p"}
	if !c.ObjectVisible(pod, obj("dev", map[string]any{"app": "gps"}), noLookup(t)) {
		t.Error("matching pod hidden")
	}
	if c.ObjectVisible(pod, obj("dev", map[string]any{"app": "other"}), noLookup(t)) {
		t.Error("non-matching pod visible")
	}
	if c.ObjectVisible(pod, obj("dev", nil), noLookup(t)) {
		t.Error("unlabelled pod visible")
	}
	if !c.ObjectVisible(node, obj("", nil), noLookup(t)) {
		t.Error("the selector hid a cluster-scoped object")
	}
	// Events have no useful labels: the involved object's decide.
	if !c.ObjectVisible(ev, event("dev", ref), lookup(true, map[string]string{"app": "gps"})) {
		t.Error("event about a matching pod hidden")
	}
	if c.ObjectVisible(ev, event("dev", ref), lookup(true, map[string]string{"app": "other"})) {
		t.Error("event about a hidden pod visible: leaks its name and state")
	}
	if c.ObjectVisible(ev, event("dev", ref), lookup(false, nil)) {
		t.Error("event about a pod that can't be read is visible")
	}
}

// --- View: what comes out -------------------------------------------------

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fromJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// container has every kind of value that must never come out.
const container = `{"name":"app","image":"registry/app:1","resources":{"limits":{"memory":"128Mi"}},
 "env":[{"name":"DB_PASSWORD","value":"s3cr3t-env"},{"name":"FROM_SECRET","valueFrom":{"secretKeyRef":{"name":"db","key":"pw"}}}],
 "envFrom":[{"secretRef":{"name":"db-creds"}},{"configMapRef":{"name":"settings"}}],
 "terminationMessagePath":"/dev/termination-log"}`

const podJSON = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"app-1","namespace":"dev","labels":{"app":"gps"},
 "annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{\"password\":\"s3cr3t-annotation\"}"},
 "managedFields":[{"manager":"kubectl"}],
 "ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"app-rs"},{"apiVersion":"example.com/v1","kind":"Hidden","name":"h"}]},
 "spec":{"nodeName":"worker-1","containers":[` + container + `],"volumes":[{"name":"creds","secret":{"secretName":"db-creds"}}]},
 "status":{"phase":"Running","podIP":"10.42.0.7",
  "conditions":[{"type":"Ready","status":"False","reason":"ContainersNotReady","message":"Bearer abcdefghijklmnop"}],
  "containerStatuses":[{"name":"app","ready":false,"restartCount":4,
   "lastState":{"terminated":{"reason":"OOMKilled","exitCode":137,"message":"s3cr3t-termination"}},
   "state":{"waiting":{"reason":"CrashLoopBackOff","message":"back-off"}}}]}}`

func TestViewPodNeverLeaks(t *testing.T) {
	c := compile(t, spec())
	pod, _ := c.ResolveKind("", "Pod")
	out := mustJSON(t, c.View(pod, fromJSON(t, podJSON)))
	for _, secret := range []string{"s3cr3t", "annotations", "managedFields", "abcdefghijklmnop", `"env"`, `"envFrom"`, "Hidden"} {
		if strings.Contains(out, secret) {
			t.Errorf("view contains %q:\n%s", secret, out)
		}
	}
	for _, want := range []string{
		`"envNames":["DB_PASSWORD","FROM_SECRET"]`, `"envFromNames":["secretRef/db-creds","configMapRef/settings"]`,
		`"restartCount":4`, `"reason":"OOMKilled"`, `"exitCode":137`, `"phase":"Running"`, `"nodeName":"worker-1"`,
		`"secretName":"db-creds"`, `"kind":"ReplicaSet"`, `"image":"registry/app:1"`, `"memory":"128Mi"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %s:\n%s", want, out)
		}
	}
}

func TestViewExposeCantPullParents(t *testing.T) {
	c := compile(t, spec())
	dep, _ := c.ResolveKind("apps", "Deployment")
	d := fromJSON(t, `{"metadata":{"name":"app","namespace":"dev"},"spec":{"replicas":2,
	  "template":{"metadata":{"labels":{"app":"gps"}},"spec":{"containers":[`+container+`]}}},
	  "status":{"readyReplicas":1,"conditions":[{"type":"Available","status":"False","message":"`+strings.Repeat("x", 500)+`"}]}}`)
	out := c.View(dep, d)
	s := mustJSON(t, out)
	if strings.Contains(s, "s3cr3t") || strings.Contains(s, `"env"`) {
		t.Fatalf("expose of a parent leaked env:\n%s", s)
	}
	if !strings.Contains(s, `"replicas":2`) || !strings.Contains(s, `"envNames":["DB_PASSWORD","FROM_SECRET"]`) {
		t.Errorf("safe view damaged by the parent expose paths:\n%s", s)
	}
	msg := out["status"].(map[string]any)["conditions"].([]any)[0].(map[string]any)["message"].(string)
	if len(msg) > maxMessage {
		t.Errorf("message is %d bytes, want ≤ %d", len(msg), maxMessage)
	}
}

func TestViewConfigMap(t *testing.T) {
	c := compile(t, spec())
	cm, _ := c.ResolveKind("", "ConfigMap")
	s := mustJSON(t, c.View(cm, fromJSON(t, `{"metadata":{"name":"c","namespace":"dev"},
	  "data":{"logLevel":"debug","password":"s3cr3t-cm"},"binaryData":{"blob":"czNjcjN0"}}`)))
	if strings.Contains(s, "s3cr3t") || strings.Contains(s, "czNjcjN0") {
		t.Errorf("ConfigMap values leaked:\n%s", s)
	}
	for _, want := range []string{`"dataKeys":["blob","logLevel","password"]`, `"data":{"logLevel":"debug"}`} {
		if !strings.Contains(s, want) {
			t.Errorf("lacks %s:\n%s", want, s)
		}
	}
}

func TestViewExposeScalar(t *testing.T) {
	c := compile(t, spec())
	hr, _ := c.ResolveKind("", "HelmRelease")
	out := c.View(hr, fromJSON(t, `{"metadata":{"name":"r","namespace":"flux-system"},
	  "spec":{"interval":"10m","values":{"password":"s3cr3t-values"},"chart":{"spec":{"chart":"notes","version":"1.2.0"}}},
	  "status":{"conditions":[{"type":"Ready","status":"True","message":"Helm install succeeded"}]}}`))
	s := mustJSON(t, out)
	if strings.Contains(s, "s3cr3t") {
		t.Errorf("Helm values leaked:\n%s", s)
	}
	for _, want := range []string{`"interval":"10m"`, `"chart":"notes"`, `"message":"Helm install succeeded"`} {
		if !strings.Contains(s, want) {
			t.Errorf("lacks %s:\n%s", want, s)
		}
	}
}

func TestViewOwnersWithSelector(t *testing.T) {
	c := compile(t, mod(func(s *avv1.AgentViewPolicySpec) {
		s.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": "gps"}}
	}))
	pod, _ := c.ResolveKind("", "Pod")
	if s := mustJSON(t, c.View(pod, fromJSON(t, podJSON))); strings.Contains(s, "ownerReferences") {
		t.Errorf("owners kept although their labels are unknown:\n%s", s)
	}
}

func TestViewRefuses(t *testing.T) {
	c := compile(t, spec())
	if c.View(Kind{GroupKind: schema.GroupKind{Kind: "Secret"}, Namespaced: true}, fromJSON(t, `{"data":{"pw":"x"}}`)) != nil {
		t.Error("a Secret got a view")
	}
	if c.View(Kind{GroupKind: schema.GroupKind{Group: "example.com", Kind: "Widget"}}, map[string]any{}) != nil {
		t.Error("a kind without a view got one")
	}
}

func TestStripFloorAnyDepth(t *testing.T) {
	v := fromJSON(t, `{"a":[{"b":{"env":[{"value":"x"}],"annotations":{"k":"v"},"keep":1}}],"stringData":{"k":"v"},"message":"password=hunter2"}`)
	stripFloor(v)
	if s := mustJSON(t, v); s != `{"a":[{"b":{"keep":1}}],"message":"password=[REDACTED]"}` {
		t.Errorf("got %s", s)
	}
}

func TestLogsAndSummary(t *testing.T) {
	c := compile(t, spec())
	if l, b, ok := c.Logs("dev"); !ok || l != DefaultMaxLines || b != DefaultMaxBytes {
		t.Errorf("dev logs = %d, %d, %v", l, b, ok)
	}
	if _, _, ok := c.Logs("gps-tracker"); ok {
		t.Error("logs granted outside logs.namespaces")
	}
	s := mustJSON(t, c.Summary())
	for _, want := range []string{`"policy":"agent-default"`, `"Widget.example.com (no safe view: not served)"`, `"clusterKinds":["Namespace","Node"]`} {
		if !strings.Contains(s, want) {
			t.Errorf("summary lacks %s: %s", want, s)
		}
	}
	if c.Name() != "agent-default" {
		t.Error(c.Name())
	}
}

// Every kind in the design doc's example policy has a view.
func TestDesignKindsHaveViews(t *testing.T) {
	for _, gk := range []schema.GroupKind{
		{Kind: "Pod"}, {Kind: "Service"}, {Kind: "Event"}, {Kind: "ConfigMap"}, {Kind: "PersistentVolumeClaim"},
		{Kind: "Node"}, {Kind: "Namespace"}, {Kind: "PersistentVolume"}, {Group: "storage.k8s.io", Kind: "StorageClass"},
		{Group: "apps", Kind: "Deployment"}, {Group: "apps", Kind: "StatefulSet"}, {Group: "apps", Kind: "DaemonSet"}, {Group: "apps", Kind: "ReplicaSet"},
		{Group: "batch", Kind: "Job"}, {Group: "batch", Kind: "CronJob"}, {Group: "networking.k8s.io", Kind: "Ingress"},
		{Group: fluxHelm, Kind: "HelmRelease"}, {Group: fluxKustom, Kind: "Kustomization"},
		{Group: fluxSource, Kind: "GitRepository"}, {Group: fluxSource, Kind: "HelmRepository"}, {Group: fluxSource, Kind: "OCIRepository"},
		{Group: certManager, Kind: "Certificate"}, {Group: certManager, Kind: "CertificateRequest"},
		{Group: certManager, Kind: "Issuer"}, {Group: certManager, Kind: "ClusterIssuer"},
	} {
		if !HasView(gk) {
			t.Errorf("%s has no view", gk)
		}
	}
}
