package policy

import (
	"reflect"
	"testing"

	avv1 "agentview/api/v1alpha1"
)

// The reconciler checks RBAC only for kinds the server can serve, in a
// stable order (so the condition message doesn't flap between reconciles).
func TestAccessors(t *testing.T) {
	p := &avv1.AgentViewPolicy{Spec: avv1.AgentViewPolicySpec{
		Subject:    avv1.SubjectRef{Namespace: "agentview", Name: "agentview-client"},
		Namespaces: []string{"b", "a"},
		Resources: []avv1.ResourceSet{
			{Group: "apps", Kinds: []string{"Deployment"}},
			{Group: "", Kinds: []string{"Pod"}},
			{Group: "example.com", Kinds: []string{"Widget"}}, // no safe view
		},
		ClusterResources: []avv1.ResourceSet{{Group: "", Kinds: []string{"Node"}}},
		Logs:             &avv1.LogsGrant{Namespaces: []string{"b", "a"}},
	}}
	c, err := Compile(p)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, k := range c.Kinds() {
		got = append(got, k.String())
	}
	if want := []string{"Deployment.apps", "Node", "Pod"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Kinds: %v, want %v", got, want)
	}
	if got := c.LogNamespaces(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("LogNamespaces: %v", got)
	}
	if c.Subject() != "system:serviceaccount:agentview:agentview-client" {
		t.Errorf("Subject: %s", c.Subject())
	}
}
