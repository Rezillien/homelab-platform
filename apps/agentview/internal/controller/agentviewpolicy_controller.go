// Package controller is the AgentViewPolicy reconciler.
//
// It never decides what the agent sees: the MCP server reads the policy
// live on every call and compiles it itself. The reconciler only *reports*,
// through status conditions, so the user can see from `kubectl get avp`:
//   - Ignored: this policy isn't the served one, so it has no effect;
//   - Ready: the served policy is valid (the same Compile the server runs);
//   - PolicyWithinRBAC: the ServiceAccount can really read what the policy
//     names (SelfSubjectAccessReview). False doesn't stop serving: those
//     reads fail with a clear tool error, and this condition explains why.
//
// It never creates or changes RBAC: that would need `escalate` and `bind`,
// the rights that turn a read-only operator into a privileged one.
package controller

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	avv1 "agentview/api/v1alpha1"
	"agentview/internal/policy"
)

// Condition types.
const (
	Ready      = "Ready"
	WithinRBAC = "PolicyWithinRBAC"
	Ignored    = "Ignored"
)

// Resync is how often the served policy is checked again without a change
// to it: RBAC lives in other objects (Roles, bindings) that we don't watch.
const Resync = 10 * time.Minute

const (
	maxProblems = 10   // listed in the condition message, then "and N more"
	maxMessage  = 1024 // the API allows 32 KiB; kubectl output doesn't
)

// Reconciler reports on AgentViewPolicy objects. Client runs as the
// AgentView ServiceAccount, the same identity the MCP server reads with,
// so its SelfSubjectAccessReviews answer for the server too.
type Reconciler struct {
	Client     client.Client
	Mapper     meta.RESTMapper // kind -> resource name and scope
	PolicyName string          // the served policy (-policy, agent-default)
}

// The rights the reconciler itself needs. controller-gen turns these into
// config/rbac/role.yaml (make manifests). The reads the policy names are
// granted separately, per namespace, never here.
// +kubebuilder:rbac:groups=agentview.homelab.dev,resources=agentviewpolicies,verbs=get;list;watch
// +kubebuilder:rbac:groups=agentview.homelab.dev,resources=agentviewpolicies/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=authorization.k8s.io,resources=selfsubjectaccessreviews,verbs=create

// Reconcile is level-triggered: it looks at the policy as it is now and
// writes the whole status again, whatever event brought it here.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var p avv1.AgentViewPolicy
	if err := r.Client.Get(ctx, req.NamespacedName, &p); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err) // deleted: nothing to report on
	}
	orig := p.DeepCopy()
	conds := &p.Status.Conditions
	set := func(typ string, status metav1.ConditionStatus, reason, msg string) {
		// SetStatusCondition keeps lastTransitionTime when the status
		// doesn't change, so an unchanged check writes nothing new.
		meta.SetStatusCondition(conds, metav1.Condition{
			Type: typ, Status: status, Reason: reason, Message: cut(msg),
			ObservedGeneration: p.Generation,
		})
	}

	var result ctrl.Result
	var checkErr error
	if p.Name != r.PolicyName {
		set(Ignored, metav1.ConditionTrue, "NotServed",
			fmt.Sprintf("only the policy named %q is served; this one has no effect", r.PolicyName))
		meta.RemoveStatusCondition(conds, Ready)
		meta.RemoveStatusCondition(conds, WithinRBAC)
	} else {
		meta.RemoveStatusCondition(conds, Ignored)
		c, err := policy.Compile(&p)
		if err != nil {
			set(Ready, metav1.ConditionFalse, "Invalid", err.Error())
			set(WithinRBAC, metav1.ConditionUnknown, "PolicyInvalid", "not checked: the policy is invalid")
			// No requeue: only an edit can fix it, and an edit is an event.
		} else {
			set(Ready, metav1.ConditionTrue, "Valid", "served to "+c.Subject())
			status, reason, msg, err := r.checkRBAC(ctx, c)
			set(WithinRBAC, status, reason, msg)
			checkErr = err
			result.RequeueAfter = Resync
		}
	}

	p.Status.ObservedGeneration = p.Generation
	// A merge patch of status only: no conflict with an edit to spec.
	if err := r.Client.Status().Patch(ctx, &p, client.MergeFrom(orig)); err != nil {
		return ctrl.Result{}, err
	}
	if checkErr != nil {
		return ctrl.Result{}, checkErr // retried with backoff; status already says Unknown
	}
	return result, nil
}

// access is one question for SelfSubjectAccessReview.
type access struct{ verb, group, resource, subresource, namespace string }

func (a access) String() string {
	s := a.verb + " " + a.resource
	if a.subresource != "" {
		s += "/" + a.subresource
	}
	if a.group != "" {
		s += "." + a.group
	}
	if a.namespace != "" {
		return s + " in " + a.namespace
	}
	return s + " (cluster-wide)"
}

// checkRBAC asks the API server, for every (kind, namespace) the policy
// names, whether this ServiceAccount may get and list it (separately: a
// Role can grant one without the other), and get pods/log where logs are
// granted. It's the API server's own answer, not our reading of Roles.
func (r *Reconciler) checkRBAC(ctx context.Context, c *policy.Compiled) (metav1.ConditionStatus, string, string, error) {
	var problems []string
	var checks []access
	namespaces := c.Namespaces()
	sort.Strings(namespaces)

	for _, k := range c.Kinds() {
		name := k.Kind
		if k.Group != "" {
			name += "." + k.Group
		}
		m, err := r.Mapper.RESTMapping(k.GroupKind)
		if meta.IsNoMatchError(err) {
			problems = append(problems, name+": not in the API (CRD not installed?)")
			continue
		}
		if err != nil {
			return metav1.ConditionUnknown, "CheckFailed", err.Error(), err
		}
		apiNamespaced := m.Scope.Name() == meta.RESTScopeNameNamespace
		if apiNamespaced != k.Namespaced {
			want := "resources"
			if !apiNamespaced {
				want = "clusterResources"
			}
			problems = append(problems, fmt.Sprintf("%s: wrong list, it belongs in %s", name, want))
			continue
		}
		scopes := []string{""}
		if k.Namespaced {
			scopes = namespaces
		}
		for _, ns := range scopes {
			for _, verb := range []string{"get", "list"} {
				checks = append(checks, access{verb, m.Resource.Group, m.Resource.Resource, "", ns})
			}
		}
	}
	for _, ns := range c.LogNamespaces() {
		checks = append(checks, access{"get", "", "pods", "log", ns})
	}

	for _, a := range checks {
		ok, err := r.allowed(ctx, a)
		if err != nil {
			// Unknown, not False: we don't know, so we don't claim either way.
			return metav1.ConditionUnknown, "CheckFailed", err.Error(), err
		}
		if !ok {
			problems = append(problems, "cannot "+a.String())
		}
	}

	if len(problems) == 0 {
		return metav1.ConditionTrue, "Covered", fmt.Sprintf("RBAC allows all %d reads the policy names", len(checks)), nil
	}
	return metav1.ConditionFalse, "NotCovered", list(problems), nil
}

// allowed asks the API server about the caller itself. SelfSubject, not
// SubjectAccessReview: the latter can ask about anyone, which is a right
// the operator doesn't need (D7).
func (r *Reconciler) allowed(ctx context.Context, a access) (bool, error) {
	review := &authv1.SelfSubjectAccessReview{Spec: authv1.SelfSubjectAccessReviewSpec{
		ResourceAttributes: &authv1.ResourceAttributes{
			Namespace: a.namespace, Verb: a.verb, Group: a.group,
			Resource: a.resource, Subresource: a.subresource,
		},
	}}
	if err := r.Client.Create(ctx, review); err != nil {
		return false, fmt.Errorf("SelfSubjectAccessReview %s: %w", a, err)
	}
	return review.Status.Allowed, nil
}

func list(problems []string) string {
	shown := problems
	if len(shown) > maxProblems {
		shown = shown[:maxProblems]
	}
	s := strings.Join(shown, "; ")
	if more := len(problems) - len(shown); more > 0 {
		s += fmt.Sprintf("; and %d more", more)
	}
	return s
}

func cut(s string) string {
	if len(s) <= maxMessage {
		return s
	}
	return strings.ToValidUTF8(s[:maxMessage], "") + "…"
}

// SetupWithManager watches AgentViewPolicy. GenerationChangedPredicate
// drops updates that don't change spec: our own status writes would
// otherwise trigger the next reconcile, forever. RBAC changes aren't
// watched at all; Resync catches them.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&avv1.AgentViewPolicy{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Named("agentviewpolicy").
		Complete(r)
}
