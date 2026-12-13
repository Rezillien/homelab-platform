// The reconciler against envtest. The reconciler runs as a user with only
// the RBAC each test grants, so PolicyWithinRBAC comes from the API
// server's real answers, the same way it will for the ServiceAccount.
package controller

import (
	"context"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	avv1 "agentview/api/v1alpha1"
	"agentview/internal/testenv"
)

var (
	admin    client.Client
	ctx      = context.Background()
	bindings int
)

func TestMain(m *testing.M) {
	testenv.Main(m, func(_ *rest.Config, k client.Client) { admin = k })
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// reconcilerAs returns a reconciler that runs as a new user. The user can
// always read policies and patch their status (the reconciler's own
// rights, config/rbac/role.yaml); everything else comes from grant.
func reconcilerAs(t *testing.T, user, served string, grant func(user string)) *Reconciler {
	t.Helper()
	ucfg, err := testenv.User(user)
	must(t, err)
	bind(t, user, "", rbacv1.PolicyRule{
		APIGroups: []string{avv1.GroupVersion.Group},
		Resources: []string{"agentviewpolicies", "agentviewpolicies/status"},
		Verbs:     []string{"get", "list", "watch", "update", "patch"},
	})
	if grant != nil {
		grant(user)
	}
	c, err := client.New(ucfg, client.Options{Scheme: testenv.Scheme})
	must(t, err)
	hc, err := rest.HTTPClientFor(ucfg)
	must(t, err)
	mapper, err := apiutil.NewDynamicRESTMapper(ucfg, hc)
	must(t, err)
	return &Reconciler{Client: c, Mapper: mapper, PolicyName: served}
}

// bind grants rules to user: cluster-wide when ns is "", else in ns only
// (a RoleBinding to a ClusterRole, the pattern uses).
func bind(t *testing.T, user, ns string, rules ...rbacv1.PolicyRule) {
	t.Helper()
	bindings++
	name := fmt.Sprintf("%s-%d", user, bindings)
	must(t, admin.Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}, Rules: rules}))
	subj := []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: user}}
	ref := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: name}
	if ns == "" {
		must(t, admin.Create(ctx, &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}, Subjects: subj, RoleRef: ref}))
		return
	}
	must(t, admin.Create(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Subjects: subj, RoleRef: ref}))
}

func namespace(t *testing.T, name string) {
	t.Helper()
	must(t, client.IgnoreAlreadyExists(admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})))
}

func create(t *testing.T, name string, spec avv1.AgentViewPolicySpec) {
	t.Helper()
	must(t, admin.Create(ctx, &avv1.AgentViewPolicy{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: spec}))
}

// reconcile runs one reconcile and returns the policy as stored after it.
func reconcile(t *testing.T, r *Reconciler, name string) (ctrl.Result, *avv1.AgentViewPolicy) {
	t.Helper()
	res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: name}})
	must(t, err)
	var p avv1.AgentViewPolicy
	must(t, admin.Get(ctx, types.NamespacedName{Name: name}, &p))
	return res, &p
}

func cond(t *testing.T, p *avv1.AgentViewPolicy, typ string, want metav1.ConditionStatus, reason string) *metav1.Condition {
	t.Helper()
	c := meta.FindStatusCondition(p.Status.Conditions, typ)
	if c == nil {
		t.Fatalf("%s: no %s condition in %+v", p.Name, typ, p.Status.Conditions)
	}
	if c.Status != want || c.Reason != reason {
		t.Fatalf("%s: %s = %s/%s (%s), want %s/%s", p.Name, typ, c.Status, c.Reason, c.Message, want, reason)
	}
	if c.ObservedGeneration != p.Generation {
		t.Errorf("%s: %s observedGeneration %d, want %d", p.Name, typ, c.ObservedGeneration, p.Generation)
	}
	return c
}

func spec(namespaces ...string) avv1.AgentViewPolicySpec {
	return avv1.AgentViewPolicySpec{
		Subject:    avv1.SubjectRef{Namespace: "agentview", Name: "agentview-client"},
		Namespaces: namespaces,
		Resources:  []avv1.ResourceSet{{Group: "", Kinds: []string{"Pod"}}},
		ClusterResources: []avv1.ResourceSet{
			{Group: "", Kinds: []string{"Node"}},
		},
		Logs: &avv1.LogsGrant{Namespaces: namespaces[:1]},
	}
}

var (
	readPods  = rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list"}}
	readLogs  = rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods/log"}, Verbs: []string{"get"}}
	readNodes = rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"nodes"}, Verbs: []string{"get", "list"}}
)

// Any policy but the served one gets Ignored and nothing else (D3).
func TestIgnored(t *testing.T) {
	r := reconcilerAs(t, "ignored", "served-1", nil)
	create(t, "not-served-1", spec("dev"))
	res, p := reconcile(t, r, "not-served-1")
	cond(t, p, Ignored, metav1.ConditionTrue, "NotServed")
	for _, typ := range []string{Ready, WithinRBAC} {
		if meta.FindStatusCondition(p.Status.Conditions, typ) != nil {
			t.Errorf("an ignored policy has %s", typ)
		}
	}
	if res.RequeueAfter != 0 {
		t.Errorf("an ignored policy is requeued after %v", res.RequeueAfter)
	}
	if p.Status.ObservedGeneration != p.Generation {
		t.Errorf("observedGeneration %d, want %d", p.Status.ObservedGeneration, p.Generation)
	}
}

// The CRD accepts it, Compile doesn't: Node both namespaced and cluster-wide.
// The reconciler shows the server's own verdict, so the user sees why
// nothing is served before the agent finds out.
func TestInvalid(t *testing.T) {
	r := reconcilerAs(t, "invalid", "invalid-1", nil)
	s := spec("dev")
	s.Resources = append(s.Resources, avv1.ResourceSet{Group: "", Kinds: []string{"Node"}})
	create(t, "invalid-1", s)
	res, p := reconcile(t, r, "invalid-1")
	c := cond(t, p, Ready, metav1.ConditionFalse, "Invalid")
	if !strings.Contains(c.Message, "both cluster-scoped and namespaced") {
		t.Errorf("message doesn't say why: %s", c.Message)
	}
	cond(t, p, WithinRBAC, metav1.ConditionUnknown, "PolicyInvalid")
	if res.RequeueAfter != 0 {
		t.Errorf("an invalid policy is requeued after %v; only an edit fixes it", res.RequeueAfter)
	}
}

// Every read granted: pods in both namespaces, logs in the first, nodes.
func TestWithinRBAC(t *testing.T) {
	namespace(t, "cov-a")
	namespace(t, "cov-b")
	r := reconcilerAs(t, "covered", "covered-1", func(u string) {
		bind(t, u, "cov-a", readPods, readLogs)
		bind(t, u, "cov-b", readPods)
		bind(t, u, "", readNodes)
	})
	create(t, "covered-1", spec("cov-a", "cov-b"))
	res, p := reconcile(t, r, "covered-1")
	cond(t, p, Ready, metav1.ConditionTrue, "Valid")
	c := cond(t, p, WithinRBAC, metav1.ConditionTrue, "Covered")
	// pods: 2 namespaces x get/list; nodes: get/list; pods/log in cov-a.
	if !strings.Contains(c.Message, "all 7 reads") {
		t.Errorf("message: %s", c.Message)
	}
	if res.RequeueAfter != Resync {
		t.Errorf("RequeueAfter %v, want %v: RBAC changes aren't watched", res.RequeueAfter, Resync)
	}
	if meta.FindStatusCondition(p.Status.Conditions, Ignored) != nil {
		t.Error("the served policy is Ignored")
	}
}

// Each kind of gap is named in the message, and none of them stops Ready.
func TestNotCovered(t *testing.T) {
	namespace(t, "gap-a")
	namespace(t, "gap-b")
	r := reconcilerAs(t, "gaps", "gaps-1", func(u string) {
		bind(t, u, "gap-a", readPods) // nothing in gap-b, no logs, no nodes
		bind(t, u, "", rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"nodes"}, Verbs: []string{"get"}})
	})
	s := spec("gap-a", "gap-b")
	s.Resources = append(s.Resources, avv1.ResourceSet{Group: "helm.toolkit.fluxcd.io", Kinds: []string{"HelmRelease"}})
	s.ClusterResources = append(s.ClusterResources, avv1.ResourceSet{Group: "", Kinds: []string{"Service"}})
	create(t, "gaps-1", s)
	_, p := reconcile(t, r, "gaps-1")
	cond(t, p, Ready, metav1.ConditionTrue, "Valid")
	c := cond(t, p, WithinRBAC, metav1.ConditionFalse, "NotCovered")
	for _, want := range []string{
		"cannot get pods in gap-b",
		"cannot list pods in gap-b",
		"cannot get pods/log in gap-a",
		"cannot list nodes (cluster-wide)",
		"HelmRelease.helm.toolkit.fluxcd.io: not in the API",
		"Service: wrong list, it belongs in resources",
	} {
		if !strings.Contains(c.Message, want) {
			t.Errorf("message lacks %q: %s", want, c.Message)
		}
	}
	for _, granted := range []string{"pods in gap-a;", "get nodes"} {
		if strings.Contains(c.Message, granted) {
			t.Errorf("message names a granted read %q: %s", granted, c.Message)
		}
	}
}

// A second reconcile with nothing changed keeps lastTransitionTime, and
// fixing RBAC flips the condition on the next reconcile (the Resync).
func TestRBACFixedLater(t *testing.T) {
	namespace(t, "fix-a")
	r := reconcilerAs(t, "fixer", "fix-1", func(u string) { bind(t, u, "", readNodes) })
	s := spec("fix-a")
	s.Logs = nil
	create(t, "fix-1", s)
	_, p := reconcile(t, r, "fix-1")
	first := *cond(t, p, WithinRBAC, metav1.ConditionFalse, "NotCovered")

	_, p = reconcile(t, r, "fix-1")
	if again := cond(t, p, WithinRBAC, metav1.ConditionFalse, "NotCovered"); !again.LastTransitionTime.Equal(&first.LastTransitionTime) {
		t.Errorf("lastTransitionTime moved without a change: %v -> %v", first.LastTransitionTime, again.LastTransitionTime)
	}

	bind(t, "fixer", "fix-a", readPods)
	_, p = reconcile(t, r, "fix-1")
	cond(t, p, WithinRBAC, metav1.ConditionTrue, "Covered")
}

// A deleted policy is not an error: there's nothing left to report on.
func TestDeleted(t *testing.T) {
	r := reconcilerAs(t, "deleter", "gone-1", nil)
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "gone-1"}}); err != nil {
		t.Fatal(err)
	}
}

func TestMessageLimits(t *testing.T) {
	var many []string
	for i := range 25 {
		many = append(many, fmt.Sprintf("p%d", i))
	}
	if got := list(many); !strings.HasSuffix(got, "; and 15 more") || strings.Contains(got, "p10") {
		t.Errorf("list: %s", got)
	}
	if got := cut(strings.Repeat("é", 1000)); len(got) > maxMessage+len("…") {
		t.Errorf("cut: %d bytes", len(got))
	}
}
