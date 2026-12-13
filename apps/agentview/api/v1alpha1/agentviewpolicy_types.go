package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The design: docs/agentview.md. The rules below run in the API
// server (OpenAPI schema and CEL), so an invalid policy never gets stored.
// The policy engine checks the same things again in code: the
// CRD can be edited or missing in a cluster, the code can't.

// AgentViewPolicySpec is what the agent may see. Deny by default: anything
// not named here is hidden.
// +kubebuilder:validation:XValidation:rule="!has(self.logs) || self.logs.namespaces.all(n, n in self.namespaces)",message="logs.namespaces must be a subset of namespaces"
type AgentViewPolicySpec struct {
	// Subject is the one caller this policy serves: a ServiceAccount whose
	// token AgentView verifies with TokenReview.
	Subject SubjectRef `json:"subject"`

	// Namespaces the namespaced kinds in Resources are visible in.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +listType=set
	Namespaces []string `json:"namespaces"`

	// ClusterResources are the cluster-scoped kinds the caller may read.
	// +optional
	// +kubebuilder:validation:MaxItems=16
	// +listType=atomic
	ClusterResources []ResourceSet `json:"clusterResources,omitempty"`

	// Resources are the namespaced kinds the caller may read, in every
	// namespace of Namespaces.
	// +optional
	// +kubebuilder:validation:MaxItems=32
	// +listType=atomic
	Resources []ResourceSet `json:"resources,omitempty"`

	// LabelSelector narrows every namespaced object further. Empty or
	// missing: every object of an allowed kind.
	// +optional
	LabelSelector *metav1.LabelSelector `json:"labelSelector,omitempty"`

	// Expose adds scalar fields to a kind's built-in safe view.
	// +optional
	// +kubebuilder:validation:MaxItems=32
	// +listType=atomic
	Expose []ExposeRule `json:"expose,omitempty"`

	// Logs grants pod logs. Missing: no logs at all.
	// +optional
	Logs *LogsGrant `json:"logs,omitempty"`
}

// SubjectRef names a ServiceAccount.
type SubjectRef struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// ResourceSet is a list of kinds in one API group.
// +kubebuilder:validation:XValidation:rule="!(size(self.group) == 0 && self.kinds.exists(k, k == 'Secret'))",message="the Secret kind can never be allowed"
type ResourceSet struct {
	// Group is the API group; empty for the core group (Pod, Service…).
	// +kubebuilder:validation:MaxLength=253
	Group string `json:"group"`
	// Kinds as written in the objects: Pod, Deployment, HelmRelease.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[A-Z][A-Za-z0-9]*$`
	// +listType=set
	Kinds []string `json:"kinds"`
}

// ExposeRule adds fields to one kind's safe view. Each path must end at a
// scalar (string, number, bool): AgentView drops anything else at response
// time, so a path to a parent can't pull in the fields under it.
// +kubebuilder:validation:XValidation:rule="self.paths.all(p, !p.startsWith('metadata.annotations') && !p.split('.').exists(s, s == 'env' || s == 'envFrom'))",message="expose paths may not touch annotations or env"
type ExposeRule struct {
	// +kubebuilder:validation:MaxLength=253
	Group string `json:"group"`
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[A-Z][A-Za-z0-9]*$`
	Kind string `json:"kind"`
	// Dotted paths without wildcards, e.g. spec.interval.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=128
	// +kubebuilder:validation:items:Pattern=`^[a-z][A-Za-z0-9]*(\.[a-z][A-Za-z0-9]*)*$`
	// +listType=set
	Paths []string `json:"paths"`
}

// LogsGrant allows pod logs in some namespaces, capped. Only the last hour
// is ever read.
type LogsGrant struct {
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=63
	// +listType=set
	Namespaces []string `json:"namespaces"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=500
	// +kubebuilder:default=200
	// +optional
	MaxLines int32 `json:"maxLines,omitempty"`
	// +kubebuilder:validation:Minimum=1024
	// +kubebuilder:validation:Maximum=262144
	// +kubebuilder:default=65536
	// +optional
	MaxBytes int32 `json:"maxBytes,omitempty"`
}

// AgentViewPolicyStatus is written by the reconciler. Nothing
// reads it to make an access decision.
type AgentViewPolicyStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Ready, PolicyWithinRBAC (on the served policy), Ignored (on any other).
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// AgentViewPolicy is the agent's view of the cluster. Only the one named
// by the server's -policy flag (agent-default) is served.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=avp
// +kubebuilder:printcolumn:name="Subject",type=string,JSONPath=`.spec.subject.name`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Within RBAC",type=string,JSONPath=`.status.conditions[?(@.type=="PolicyWithinRBAC")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type AgentViewPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AgentViewPolicySpec   `json:"spec"`
	Status AgentViewPolicyStatus `json:"status,omitempty"`
}

// AgentViewPolicyList is a list of AgentViewPolicy.
// +kubebuilder:object:root=true
type AgentViewPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentViewPolicy `json:"items"`
}

func init() {
	SchemeBuilder.Register(&AgentViewPolicy{}, &AgentViewPolicyList{})
}
