// Package policy is AgentView's security core: every decision about what
// the agent may see, as pure functions with no API calls. The MCP server
// asks it before reading (RequestAllowed), about every object
// it read (ObjectVisible) and for what to return (View, ScrubLogs).
// Design: docs/agentview.md, decisions D3–D6.
package policy

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"

	avv1 "agentview/api/v1alpha1"
)

// Errors the server turns into stable codes for the agent.
var (
	ErrKindNotAllowed      = errors.New("kind not allowed by the policy")
	ErrHardFloor           = errors.New("kind is never served") // reported to the agent as kind_not_allowed
	ErrNoSafeView          = errors.New("no safe view for this kind")
	ErrAmbiguousKind       = errors.New("kind is in more than one allowed group: name the group")
	ErrNamespaceNotAllowed = errors.New("namespace not allowed by the policy")
)

// Defaults and hard limits, the same as the CRD's.
const (
	DefaultMaxLines = 200
	DefaultMaxBytes = 65536
	maxLinesLimit   = 500
	maxBytesLimit   = 262144
	minBytesLimit   = 1024
)

// Kind is an allowed kind, as the policy names it.
type Kind struct {
	schema.GroupKind
	Namespaced bool
}

// Compiled is a validated policy, ready to answer questions. Build it
// with Compile on every call (D3: the policy is read live); it's cheap.
type Compiled struct {
	name       string
	subject    string // system:serviceaccount:<ns>:<name>
	namespaces map[string]bool
	kinds      map[schema.GroupKind]Kind
	selector   labels.Selector // labels.Everything() when the policy has none
	expose     map[schema.GroupKind][][]string
	logs       map[string]bool
	maxLines   int
	maxBytes   int
}

var (
	dnsLabel   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	kindName   = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	exposePath = regexp.MustCompile(`^[a-z][A-Za-z0-9]*(\.[a-z][A-Za-z0-9]*)*$`)
)

// Compile validates p the way the CRD does (CEL may be missing, old or
// bypassed: the code doesn't trust its input) and indexes it.
func Compile(p *avv1.AgentViewPolicy) (*Compiled, error) {
	s := p.Spec
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if !dnsLabel.MatchString(s.Subject.Namespace) || s.Subject.Name == "" {
		bad("subject: needs a namespace and a name")
	}
	c := &Compiled{
		name:       p.Name,
		subject:    "system:serviceaccount:" + s.Subject.Namespace + ":" + s.Subject.Name,
		namespaces: map[string]bool{},
		kinds:      map[schema.GroupKind]Kind{},
		expose:     map[schema.GroupKind][][]string{},
		logs:       map[string]bool{},
		selector:   labels.Everything(),
	}
	if len(s.Namespaces) == 0 {
		bad("namespaces: at least one")
	}
	for _, ns := range s.Namespaces {
		if !dnsLabel.MatchString(ns) {
			bad("namespaces: %q isn't a namespace name", ns)
		}
		c.namespaces[ns] = true
	}
	add := func(sets []avv1.ResourceSet, namespaced bool, field string) {
		for _, rs := range sets {
			for _, k := range rs.Kinds {
				gk := schema.GroupKind{Group: rs.Group, Kind: k}
				switch {
				case floorKind(rs.Group, k):
					bad("%s: %s can never be allowed", field, k)
				case !kindName.MatchString(k):
					bad("%s: %q isn't a kind", field, k)
				default:
					if prev, dup := c.kinds[gk]; dup && prev.Namespaced != namespaced {
						bad("%s: %s is listed as both cluster-scoped and namespaced", field, gk)
					}
					c.kinds[gk] = Kind{GroupKind: gk, Namespaced: namespaced}
				}
			}
		}
	}
	add(s.Resources, true, "resources")
	add(s.ClusterResources, false, "clusterResources")

	if s.LabelSelector != nil {
		sel, err := metav1.LabelSelectorAsSelector(s.LabelSelector)
		if err != nil {
			bad("labelSelector: %v", err)
		} else {
			c.selector = sel
		}
	}
	for _, e := range s.Expose {
		gk := schema.GroupKind{Group: e.Group, Kind: e.Kind}
		for _, path := range e.Paths {
			segs := split(path)
			if !exposePath.MatchString(path) || strings.HasPrefix(path, "metadata.annotations") || touchesFloor(segs) {
				bad("expose: %s %q isn't allowed", gk, path)
				continue
			}
			c.expose[gk] = append(c.expose[gk], segs)
		}
	}
	c.maxLines, c.maxBytes = DefaultMaxLines, DefaultMaxBytes
	if l := s.Logs; l != nil {
		for _, ns := range l.Namespaces {
			if !c.namespaces[ns] {
				bad("logs: namespace %q isn't in namespaces", ns)
			}
			c.logs[ns] = true
		}
		if l.MaxLines != 0 {
			c.maxLines = int(l.MaxLines)
		}
		if l.MaxBytes != 0 {
			c.maxBytes = int(l.MaxBytes)
		}
		if c.maxLines < 1 || c.maxLines > maxLinesLimit {
			bad("logs.maxLines: %d, want 1–%d", c.maxLines, maxLinesLimit)
		}
		if c.maxBytes < minBytesLimit || c.maxBytes > maxBytesLimit {
			bad("logs.maxBytes: %d, want %d–%d", c.maxBytes, minBytesLimit, maxBytesLimit)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("policy %s is invalid: %w", p.Name, err)
	}
	return c, nil
}

func touchesFloor(segs []string) bool {
	for _, s := range segs {
		if floorKeys[s] {
			return true
		}
	}
	return false
}

// Name is the policy's name.
func (c *Compiled) Name() string { return c.name }

// Subject is the username the policy serves:
// system:serviceaccount:<namespace>:<name>.
func (c *Compiled) Subject() string { return c.subject }

// Serves reports whether the policy applies to this caller (the username
// TokenReview returned). Exactly one subject: no groups (D3).
func (c *Compiled) Serves(username string) bool { return username == c.subject }

// ResolveKind maps the kind the agent asked for to an allowed kind. kind
// is matched without case, singular or plural ("pods", "Pod"). group ""
// means any allowed group; "core" means the core group. The hard floor is
// checked first, on the raw input.
func (c *Compiled) ResolveKind(group, kind string) (Kind, error) {
	if floorKind(group, kind) {
		return Kind{}, ErrHardFloor
	}
	if group == "core" {
		group = ""
	}
	anyGroup := group == ""
	var found []Kind
	for gk, k := range c.kinds {
		if (anyGroup || gk.Group == group) && kindMatches(gk.Kind, kind) {
			found = append(found, k)
		}
	}
	switch {
	case len(found) == 0:
		return Kind{}, ErrKindNotAllowed
	case len(found) > 1:
		// Group "" may also have meant the core group exactly.
		for _, k := range found {
			if k.Group == "" {
				return withView(k)
			}
		}
		return Kind{}, ErrAmbiguousKind
	}
	return withView(found[0])
}

func withView(k Kind) (Kind, error) {
	if !HasView(k.GroupKind) {
		return Kind{}, ErrNoSafeView
	}
	return k, nil
}

func kindMatches(kind, asked string) bool {
	a := strings.ToLower(strings.TrimSpace(asked))
	k := strings.ToLower(kind)
	if a == k || a == k+"s" || a == k+"es" {
		return true
	}
	return strings.HasSuffix(k, "y") && a == strings.TrimSuffix(k, "y")+"ies"
}

// RequestAllowed checks a request before anything is read: a namespaced
// kind needs an allowed namespace ("" = all allowed namespaces, which the
// server fans out over); a cluster-scoped kind takes no namespace.
func (c *Compiled) RequestAllowed(k Kind, namespace string) error {
	if !k.Namespaced {
		if namespace != "" {
			return ErrNamespaceNotAllowed
		}
		return nil
	}
	if namespace != "" && !c.namespaces[namespace] {
		return ErrNamespaceNotAllowed
	}
	return nil
}

// Namespaces lists the allowed namespaces, for fan-out.
func (c *Compiled) Namespaces() []string {
	out := make([]string, 0, len(c.namespaces))
	for ns := range c.namespaces {
		out = append(out, ns)
	}
	return out
}

// Kinds lists the kinds the policy names that the server can serve (those
// with a safe view), sorted, for the reconciler's RBAC check.
func (c *Compiled) Kinds() []Kind {
	out := make([]Kind, 0, len(c.kinds))
	for gk, k := range c.kinds {
		if HasView(gk) {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// LogNamespaces lists the namespaces where logs are granted, sorted.
func (c *Compiled) LogNamespaces() []string {
	out := make([]string, 0, len(c.logs))
	for ns := range c.logs {
		out = append(out, ns)
	}
	return sorted(out)
}

// LabelLookup finds another object's labels (for an event's involved
// object). found=false when it doesn't exist or can't be read: then the
// event is hidden, like the object.
type LabelLookup func(k Kind, namespace, name string) (lbls map[string]string, found bool)

// ObjectVisible is the one authorization rule (D6), for every object the
// server read before it returns anything about it, counts it, or reads its
// logs. An Event is visible when the object it is about is visible: its
// own labels say nothing about its subject.
func (c *Compiled) ObjectVisible(k Kind, obj map[string]any, lookup LabelLookup) bool {
	if floorKind(k.Group, k.Kind) {
		return false
	}
	if allowed, ok := c.kinds[k.GroupKind]; !ok || allowed.Namespaced != k.Namespaced || !HasView(k.GroupKind) {
		return false
	}
	ns, _ := mapAt(obj, []string{"metadata"})["namespace"].(string)
	if k.Namespaced && !c.namespaces[ns] {
		return false
	}
	if k.Namespaced && k.Group == "" && k.Kind == "Event" {
		return c.involvedVisible(obj, ns, lookup)
	}
	if !k.Namespaced {
		return true // the selector narrows namespaced objects only
	}
	return c.selector.Matches(labels.Set(stringMap(mapAt(obj, []string{"metadata"})["labels"])))
}

func (c *Compiled) involvedVisible(event map[string]any, eventNS string, lookup LabelLookup) bool {
	inv := mapAt(event, []string{"involvedObject"})
	if inv == nil {
		return false
	}
	apiVersion, _ := inv["apiVersion"].(string)
	kind, _ := inv["kind"].(string)
	name, _ := inv["name"].(string)
	ns, _ := inv["namespace"].(string)
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil || kind == "" || name == "" {
		return false
	}
	k, ok := c.kinds[schema.GroupKind{Group: gv.Group, Kind: kind}]
	if !ok || floorKind(k.Group, k.Kind) || !HasView(k.GroupKind) {
		return false
	}
	if k.Namespaced && (ns != eventNS || !c.namespaces[ns]) {
		return false
	}
	if !k.Namespaced {
		return true
	}
	if c.selector.Empty() {
		return true
	}
	lbls, found := lookup(k, ns, name)
	return found && c.selector.Matches(labels.Set(lbls))
}

// View is what the agent gets for a visible object: the kind's safe view,
// the policy's expose leaves, owner references only to kinds the policy
// shows, and the floor pass over all of it.
func (c *Compiled) View(k Kind, obj map[string]any) map[string]any {
	if !HasView(k.GroupKind) || floorKind(k.Group, k.Kind) {
		return nil
	}
	out := project(k.GroupKind, obj)
	for _, segs := range c.expose[k.GroupKind] {
		if v, ok := scalarAt(obj, segs); ok {
			setAt(out, segs, v)
		}
	}
	c.filterOwners(out)
	stripFloor(out)
	return out
}

// filterOwners keeps owner references only to kinds the policy shows.
// With a label selector, the owner's labels are unknown here, so owners
// are dropped altogether rather than guessed.
func (c *Compiled) filterOwners(out map[string]any) {
	md := mapAt(out, []string{"metadata"})
	refs, _ := md["ownerReferences"].([]any)
	if refs == nil {
		return
	}
	var kept []any
	if c.selector.Empty() {
		for _, r := range refs {
			m, _ := r.(map[string]any)
			apiVersion, _ := m["apiVersion"].(string)
			kind, _ := m["kind"].(string)
			gv, err := schema.ParseGroupVersion(apiVersion)
			if err != nil {
				continue
			}
			if k, ok := c.kinds[schema.GroupKind{Group: gv.Group, Kind: kind}]; ok && HasView(k.GroupKind) && !floorKind(k.Group, k.Kind) {
				kept = append(kept, m)
			}
		}
	}
	if kept == nil {
		delete(md, "ownerReferences")
		return
	}
	md["ownerReferences"] = kept
}

// Logs returns the log caps for a namespace, and whether logs are granted
// there at all. The pod must also be ObjectVisible.
func (c *Compiled) Logs(namespace string) (maxLines, maxBytes int, ok bool) {
	return c.maxLines, c.maxBytes, c.logs[namespace]
}

// Summary describes the policy for the whoami_policy tool.
func (c *Compiled) Summary() map[string]any {
	var namespaced, cluster, logs []string
	for gk, k := range c.kinds {
		s := gk.Kind
		if gk.Group != "" {
			s += "." + gk.Group
		}
		if !HasView(gk) {
			s += " (no safe view: not served)"
		}
		if k.Namespaced {
			namespaced = append(namespaced, s)
		} else {
			cluster = append(cluster, s)
		}
	}
	for ns := range c.logs {
		logs = append(logs, ns)
	}
	return map[string]any{
		"policy": c.name, "subject": c.subject,
		"namespaces": sorted(c.Namespaces()), "kinds": sorted(namespaced), "clusterKinds": sorted(cluster),
		"labelSelector": c.selector.String(),
		"logs":          map[string]any{"namespaces": sorted(logs), "maxLines": c.maxLines, "maxBytes": c.maxBytes},
	}
}

func stringMap(v any) map[string]string {
	m, _ := v.(map[string]any)
	out := make(map[string]string, len(m))
	for k, val := range m {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	return out
}

func sorted(ss []string) []string {
	sort.Strings(ss)
	return ss
}
