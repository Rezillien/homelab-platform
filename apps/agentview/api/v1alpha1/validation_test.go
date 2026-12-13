// The CRD's schema and CEL rules, checked against a real API server
// (envtest) with the CRD that `make manifests` generates from the markers.
package v1alpha1_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avv1 "agentview/api/v1alpha1"
	"agentview/internal/testenv"
)

var k8s client.Client

func TestMain(m *testing.M) {
	testenv.Main(m, func(_ *rest.Config, c client.Client) { k8s = c })
}

var n int

func policy(spec avv1.AgentViewPolicySpec) *avv1.AgentViewPolicy {
	n++
	return &avv1.AgentViewPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("p-%d", n)},
		Spec:       spec,
	}
}

// minimal is the smallest valid spec; each test case changes one thing.
func minimal() avv1.AgentViewPolicySpec {
	return avv1.AgentViewPolicySpec{
		Subject:    avv1.SubjectRef{Namespace: "agentview", Name: "agentview-client"},
		Namespaces: []string{"dev"},
	}
}

func with(f func(*avv1.AgentViewPolicySpec)) avv1.AgentViewPolicySpec {
	s := minimal()
	f(&s)
	return s
}

// full is the example policy from docs/agentview.md.
func full() avv1.AgentViewPolicySpec {
	return avv1.AgentViewPolicySpec{
		Subject:    avv1.SubjectRef{Namespace: "agentview", Name: "agentview-client"},
		Namespaces: []string{"dev", "gps-tracker", "ai", "infinimap", "flux-system", "cert-manager", "monitoring", "kube-system"},
		ClusterResources: []avv1.ResourceSet{
			{Group: "", Kinds: []string{"Node", "Namespace", "PersistentVolume"}},
			{Group: "storage.k8s.io", Kinds: []string{"StorageClass"}},
			{Group: "cert-manager.io", Kinds: []string{"ClusterIssuer"}},
		},
		Resources: []avv1.ResourceSet{
			{Group: "", Kinds: []string{"Pod", "Service", "Event", "ConfigMap", "PersistentVolumeClaim"}},
			{Group: "apps", Kinds: []string{"Deployment", "StatefulSet", "DaemonSet", "ReplicaSet"}},
			{Group: "helm.toolkit.fluxcd.io", Kinds: []string{"HelmRelease"}},
		},
		LabelSelector: &metav1.LabelSelector{},
		Expose: []avv1.ExposeRule{
			{Group: "helm.toolkit.fluxcd.io", Kind: "HelmRelease", Paths: []string{"spec.interval"}},
		},
		Logs: &avv1.LogsGrant{Namespaces: []string{"dev"}, MaxLines: 200, MaxBytes: 65536},
	}
}

func TestValid(t *testing.T) {
	for name, spec := range map[string]avv1.AgentViewPolicySpec{
		"minimal":                minimal(),
		"the design doc example": full(),
		"Secret in another group": with(func(s *avv1.AgentViewPolicySpec) {
			s.Resources = []avv1.ResourceSet{{Group: "example.com", Kinds: []string{"Secret"}}}
		}),
		"expose a nested scalar": with(func(s *avv1.AgentViewPolicySpec) {
			s.Expose = []avv1.ExposeRule{{Kind: "ConfigMap", Paths: []string{"data.logLevel"}}}
		}),
		"field named environment": with(func(s *avv1.AgentViewPolicySpec) {
			s.Expose = []avv1.ExposeRule{{Kind: "ConfigMap", Paths: []string{"data.environment"}}}
		}),
		"logs at the limits": with(func(s *avv1.AgentViewPolicySpec) {
			s.Logs = &avv1.LogsGrant{Namespaces: []string{"dev"}, MaxLines: 500, MaxBytes: 262144}
		}),
	} {
		t.Run(name, func(t *testing.T) {
			if err := k8s.Create(context.Background(), policy(spec)); err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}

func TestDefaults(t *testing.T) {
	p := policy(with(func(s *avv1.AgentViewPolicySpec) { s.Logs = &avv1.LogsGrant{Namespaces: []string{"dev"}} }))
	if err := k8s.Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	// Create fills p with what the API server stored, defaults included.
	if p.Spec.Logs.MaxLines != 200 || p.Spec.Logs.MaxBytes != 65536 {
		t.Errorf("log defaults = %d lines, %d bytes; want 200, 65536", p.Spec.Logs.MaxLines, p.Spec.Logs.MaxBytes)
	}
}

func TestInvalid(t *testing.T) {
	tests := []struct {
		name    string
		spec    avv1.AgentViewPolicySpec
		message string // part of the API server's error message
	}{
		{"no namespaces", with(func(s *avv1.AgentViewPolicySpec) { s.Namespaces = nil }), "spec.namespaces"},
		{"no subject name", with(func(s *avv1.AgentViewPolicySpec) { s.Subject.Name = "" }), "spec.subject.name"},
		{"bad namespace name", with(func(s *avv1.AgentViewPolicySpec) { s.Namespaces = []string{"Dev_1"} }), "spec.namespaces"},
		{"core Secret", with(func(s *avv1.AgentViewPolicySpec) {
			s.Resources = []avv1.ResourceSet{{Group: "", Kinds: []string{"Pod", "Secret"}}}
		}), "the Secret kind can never be allowed"},
		{"cluster-scoped core Secret", with(func(s *avv1.AgentViewPolicySpec) {
			s.ClusterResources = []avv1.ResourceSet{{Group: "", Kinds: []string{"Secret"}}}
		}), "the Secret kind can never be allowed"},
		{"lowercase kind", with(func(s *avv1.AgentViewPolicySpec) { s.Resources = []avv1.ResourceSet{{Kinds: []string{"pods"}}} }), "spec.resources[0].kinds[0]"},
		{"no kinds", with(func(s *avv1.AgentViewPolicySpec) { s.Resources = []avv1.ResourceSet{{Group: "apps"}} }), "spec.resources[0].kinds"},
		{"expose env", with(func(s *avv1.AgentViewPolicySpec) {
			s.Expose = []avv1.ExposeRule{{Kind: "Pod", Paths: []string{"spec.containers.env"}}}
		}), "may not touch annotations or env"},
		{"expose envFrom below", with(func(s *avv1.AgentViewPolicySpec) {
			s.Expose = []avv1.ExposeRule{{Kind: "Pod", Paths: []string{"spec.containers.envFrom.prefix"}}}
		}), "may not touch annotations or env"},
		{"expose annotations", with(func(s *avv1.AgentViewPolicySpec) {
			s.Expose = []avv1.ExposeRule{{Kind: "Pod", Paths: []string{"metadata.annotations"}}}
		}), "may not touch annotations or env"},
		{"expose wildcard", with(func(s *avv1.AgentViewPolicySpec) {
			s.Expose = []avv1.ExposeRule{{Kind: "Pod", Paths: []string{"spec.containers[*].image"}}}
		}), "spec.expose[0].paths[0]"},
		{"logs outside namespaces", with(func(s *avv1.AgentViewPolicySpec) { s.Logs = &avv1.LogsGrant{Namespaces: []string{"gps-tracker"}} }), "logs.namespaces must be a subset of namespaces"},
		{"501 log lines", with(func(s *avv1.AgentViewPolicySpec) {
			s.Logs = &avv1.LogsGrant{Namespaces: []string{"dev"}, MaxLines: 501}
		}), "spec.logs.maxLines"},
		{"log bytes too high", with(func(s *avv1.AgentViewPolicySpec) {
			s.Logs = &avv1.LogsGrant{Namespaces: []string{"dev"}, MaxBytes: 262145}
		}), "spec.logs.maxBytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := k8s.Create(context.Background(), policy(tt.spec))
			if err == nil {
				t.Fatalf("accepted; want an error mentioning %q", tt.message)
			}
			if !strings.Contains(err.Error(), tt.message) {
				t.Errorf("error %q\ndoesn't mention %q", err, tt.message)
			}
		})
	}
}

// Cluster-scoped, so a policy can't hide in a namespace the agent's view
// doesn't list. (The client drops a namespace set on a cluster-scoped
// object instead of failing, so check the CRD itself.)
func TestClusterScoped(t *testing.T) {
	var crd apiextensionsv1.CustomResourceDefinition
	if err := k8s.Get(context.Background(), client.ObjectKey{Name: "agentviewpolicies.agentview.homelab.dev"}, &crd); err != nil {
		t.Fatal(err)
	}
	if crd.Spec.Scope != apiextensionsv1.ClusterScoped {
		t.Errorf("scope = %s, want Cluster", crd.Spec.Scope)
	}
}
