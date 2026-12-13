package v1alpha1_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	avv1 "agentview/api/v1alpha1"
	avpolicy "agentview/internal/policy"
)

// The policy the HelmRelease deploys passes the CRD (schema and CEL) and
// the server's own Compile. kubeconform has no schema for this kind, so
// this is what checks clusters/homelab/apps/agentview/agentview.yaml.
func TestDeployedPolicy(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "platform", "clusters", "homelab", "apps", "agentview", "agentview.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var hr struct {
		Spec struct {
			Values struct {
				Policy map[string]any `json:"policy"`
			} `json:"values"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(b, &hr); err != nil {
		t.Fatal(err)
	}
	// Strict on the policy: a misspelt field must fail, not vanish.
	raw, err := yaml.Marshal(hr.Spec.Values.Policy)
	if err != nil {
		t.Fatal(err)
	}
	var spec avv1.AgentViewPolicySpec
	if err := yaml.UnmarshalStrict(raw, &spec); err != nil {
		t.Fatal(err)
	}
	// The chart fills in the subject (templates/policy.yaml).
	spec.Subject = avv1.SubjectRef{Namespace: "agentview", Name: "agentview-client"}
	p := &avv1.AgentViewPolicy{ObjectMeta: metav1.ObjectMeta{Name: "deployed"}, Spec: spec}
	if len(spec.Namespaces) == 0 {
		t.Fatal("no policy in the HelmRelease values")
	}
	if _, err := avpolicy.Compile(p); err != nil {
		t.Errorf("Compile: %v", err)
	}
	if err := k8s.Create(context.Background(), p); err != nil {
		t.Errorf("the API server refuses it: %v", err)
	}
}
