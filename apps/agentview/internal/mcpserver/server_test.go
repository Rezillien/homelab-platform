// The MCP server end to end against envtest: real audience-bound tokens
// (TokenRequest), real TokenReview, and a server identity with only the
// RBAC the test grants, so every refusal comes from the layer that owns it.
// The tests are written as attacks.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	avv1 "agentview/api/v1alpha1"
	"agentview/internal/testenv"
)

var (
	admin    client.Client
	adminCfg *rest.Config
	ctx      = context.Background()
)

func TestMain(m *testing.M) {
	testenv.Main(m, func(c *rest.Config, k client.Client) { adminCfg, admin = c, k })
}

// syncBuffer is the audit sink; the server writes from handler goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var (
	once    sync.Once
	ts      *httptest.Server
	audit   = &syncBuffer{}
	agent   string // a valid token for the policy's subject
	clients *kubernetes.Clientset
)

const fakeLog = "starting\nconnecting to postgres://app:hunter2@db:5432/app\npassword=hunter2\nready\n"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// setup builds the world once:
//
//	dev:  pod api (team=a, env value "hunter2"), pod other (team=b),
//	      configmap cfg (team=a), secret db, events about each
//	web:  pod web (team=a); RBAC lets the server read pods there, not deployments
//	policy agent-default: dev and web, selector team=a, logs in dev only
func setup(t *testing.T) {
	t.Helper()
	once.Do(func() {
		var err error
		clients, err = kubernetes.NewForConfig(adminCfg)
		must(t, err)
		for _, ns := range []string{"agentview", "dev", "web"} {
			must(t, admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
		}
		for _, sa := range []string{"agentview-client", "intruder"} {
			must(t, admin.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: sa, Namespace: "agentview"}}))
		}
		must(t, admin.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agentview-client-binding", Namespace: "agentview"}}))

		pod := func(ns, name, team string) *corev1.Pod {
			return &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{"team": team}},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{
					Name: "app", Image: "registry.example/app:1",
					Env: []corev1.EnvVar{{Name: "DB_PASSWORD", Value: "hunter2"}},
				}}},
			}
		}
		must(t, admin.Create(ctx, pod("dev", "api", "a")))
		must(t, admin.Create(ctx, pod("dev", "other", "b")))
		must(t, admin.Create(ctx, pod("web", "web", "a")))
		must(t, admin.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "cfg", Namespace: "dev", Labels: map[string]string{"team": "a"}},
			Data:       map[string]string{"DATABASE_URL": "postgres://app:hunter2@db/app"},
		}))
		must(t, admin.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "dev", Labels: map[string]string{"team": "a"}},
			StringData: map[string]string{"password": "hunter2"},
		}))
		event := func(name, kind, obj, msg string) {
			must(t, admin.Create(ctx, &corev1.Event{
				ObjectMeta:     metav1.ObjectMeta{Name: name, Namespace: "dev"},
				InvolvedObject: corev1.ObjectReference{APIVersion: "v1", Kind: kind, Name: obj, Namespace: "dev"},
				Reason:         "Test", Message: msg, Type: "Warning",
				LastTimestamp: metav1.Now(),
			}))
		}
		event("e-api", "Pod", "api", "Back-off restarting failed container")
		event("e-other", "Pod", "other", "other pod is hidden by the selector")
		event("e-secret", "Secret", "db", "secret db mounted")

		must(t, admin.Create(ctx, &avv1.AgentViewPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "agent-default"},
			Spec: avv1.AgentViewPolicySpec{
				Subject:    avv1.SubjectRef{Namespace: "agentview", Name: "agentview-client"},
				Namespaces: []string{"dev", "web"},
				Resources: []avv1.ResourceSet{
					{Group: "", Kinds: []string{"Pod", "Event", "ConfigMap"}},
					{Group: "apps", Kinds: []string{"Deployment"}},
				},
				LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"team": "a"}},
				Logs:          &avv1.LogsGrant{Namespaces: []string{"dev"}, MaxLines: 50, MaxBytes: 4096},
			},
		}))

		// The server's own identity: the ClusterRole from config/rbac plus
		// reads in dev and web, but no deployments in web.
		serverCfg, err := testenv.User("agentview-server")
		must(t, err)
		grant(t, "", rbacv1.PolicyRule{APIGroups: []string{avv1.GroupVersion.Group}, Resources: []string{"agentviewpolicies"}, Verbs: []string{"get"}},
			rbacv1.PolicyRule{APIGroups: []string{"authentication.k8s.io"}, Resources: []string{"tokenreviews"}, Verbs: []string{"create"}})
		read := rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods", "events", "configmaps"}, Verbs: []string{"get", "list"}}
		grant(t, "dev", read, rbacv1.PolicyRule{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get", "list"}})
		grant(t, "web", read)

		reader, err := client.New(serverCfg, client.Options{Scheme: testenv.Scheme})
		must(t, err)
		hc, err := rest.HTTPClientFor(serverCfg)
		must(t, err)
		mapper, err := apiutil.NewDynamicRESTMapper(serverCfg, hc)
		must(t, err)
		srv := New(Config{
			Reader: reader, Mapper: mapper,
			Review:     TokenReviewer(reader, "agentview"),
			Logs:       func(context.Context, string, string, *corev1.PodLogOptions) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(fakeLog)), nil },
			PolicyName: "agent-default", Audit: audit, Log: logr.Discard(),
		})
		ts = httptest.NewServer(srv.Handler())
		agent = token(t, "agentview-client", "agentview", "agentview-client-binding")
	})
}

var grants int

func grant(t *testing.T, ns string, rules ...rbacv1.PolicyRule) {
	t.Helper()
	grants++
	name := "agentview-server-" + string(rune('a'+grants))
	must(t, admin.Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}, Rules: rules}))
	subj := []rbacv1.Subject{{Kind: rbacv1.UserKind, APIGroup: rbacv1.GroupName, Name: "agentview-server"}}
	ref := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: name}
	if ns == "" {
		must(t, admin.Create(ctx, &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}, Subjects: subj, RoleRef: ref}))
		return
	}
	must(t, admin.Create(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Subjects: subj, RoleRef: ref}))
}

// token mints what scripts/agentview-token.sh will: a ServiceAccount token
// for one audience, bound to a Secret (delete the Secret: token dead).
func token(t *testing.T, sa, audience, boundSecret string) string {
	t.Helper()
	req := &authnv1.TokenRequest{}
	if audience != "" { // "" = the API server's own audience, a plain kubectl-style token
		req.Spec.Audiences = []string{audience}
	}
	if boundSecret != "" {
		var s corev1.Secret
		must(t, admin.Get(ctx, client.ObjectKey{Namespace: "agentview", Name: boundSecret}, &s))
		req.Spec.BoundObjectRef = &authnv1.BoundObjectReference{Kind: "Secret", APIVersion: "v1", Name: s.Name, UID: s.UID}
	}
	tr, err := clients.CoreV1().ServiceAccounts("agentview").CreateToken(ctx, sa, req, metav1.CreateOptions{})
	must(t, err)
	return tr.Status.Token
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

// callTool connects as the token's owner and calls one tool. Stateless:
// a new session per call is how the agent's client works too.
func callTool(t *testing.T, tok, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	sess, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(tok)}, MaxRetries: -1}, nil)
	must(t, err)
	defer sess.Close()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	must(t, err)
	return res
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// wantCode checks a failed call's code; wantOK a successful one's JSON.
func wantCode(t *testing.T, res *mcp.CallToolResult, code string) string {
	t.Helper()
	if !res.IsError || !strings.HasPrefix(text(res), code+":") {
		t.Fatalf("want %s, got error=%v %s", code, res.IsError, text(res))
	}
	return text(res)
}

func wantOK(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res.IsError {
		t.Fatalf("call failed: %s", text(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	must(t, err)
	return string(b)
}

func post(t *testing.T, auth string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// D2: only a token minted for the agentview audience gets in. A normal
// ServiceAccount token (audience: the API server) is refused, so a leaked
// kubectl credential isn't an AgentView credential, and the reverse.
func TestUnauthenticated(t *testing.T) {
	setup(t)
	apiToken := token(t, "agentview-client", "", "")
	for name, auth := range map[string]string{
		"no header":           "",
		"not bearer":          "Basic dXNlcjpwYXNz",
		"garbage":             "Bearer not-a-token",
		"API-server audience": "Bearer " + apiToken,
	} {
		if got := post(t, auth); got != http.StatusUnauthorized {
			t.Errorf("%s: HTTP %d, want 401", name, got)
		}
	}
}

// A valid token for this audience, but not the policy's subject.
func TestNotTheSubject(t *testing.T) {
	setup(t)
	wantCode(t, callTool(t, token(t, "intruder", "agentview", ""), "whoami_policy", nil), CodeUnauthenticated)
}

func TestWhoami(t *testing.T) {
	setup(t)
	out := wantOK(t, callTool(t, agent, "whoami_policy", nil))
	for _, want := range []string{`"caller":"system:serviceaccount:agentview:agentview-client"`, `"labelSelector":"team=a"`} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %s: %s", want, out)
		}
	}
}

// The hard floor, whatever the spelling.
func TestSecretsRefused(t *testing.T) {
	setup(t)
	for _, args := range []map[string]any{
		{"kind": "Secret", "namespace": "dev"},
		{"kind": "secrets", "namespace": "dev"},
		{"kind": "SECRET", "group": "core", "namespace": "dev"},
	} {
		wantCode(t, callTool(t, agent, "list_resources", args), CodeKindNotAllowed)
	}
	wantCode(t, callTool(t, agent, "get_resource", map[string]any{"kind": "Secret", "namespace": "dev", "name": "db"}), CodeKindNotAllowed)
}

// The selector hides pod "other"; env values never appear.
func TestListFiltered(t *testing.T) {
	setup(t)
	out := wantOK(t, callTool(t, agent, "list_resources", map[string]any{"kind": "Pod", "namespace": "dev"}))
	if !strings.Contains(out, `"name":"api"`) || strings.Contains(out, `"name":"other"`) {
		t.Errorf("selector not applied: %s", out)
	}
	if strings.Contains(out, "hunter2") {
		t.Errorf("env value leaked: %s", out)
	}
	if !strings.Contains(out, "DB_PASSWORD") {
		t.Errorf("env names should stay: %s", out)
	}
	// Fan-out over every allowed namespace.
	out = wantOK(t, callTool(t, agent, "list_resources", map[string]any{"kind": "Pod"}))
	if !strings.Contains(out, `"name":"web"`) || !strings.Contains(out, `"name":"api"`) {
		t.Errorf("fan-out: %s", out)
	}
	// ConfigMaps: keys, never values.
	out = wantOK(t, callTool(t, agent, "list_resources", map[string]any{"kind": "ConfigMap", "namespace": "dev"}))
	if !strings.Contains(out, "DATABASE_URL") || strings.Contains(out, "hunter2") {
		t.Errorf("configmap view: %s", out)
	}
	wantCode(t, callTool(t, agent, "list_resources", map[string]any{"kind": "Pod", "namespace": "kube-system"}), CodeNamespaceNotAllowed)
	wantCode(t, callTool(t, agent, "list_resources", map[string]any{"kind": "Pod", "labelSelector": "a in ("}), CodeInvalidArgument)
}

// Hidden and missing look the same (D6).
func TestHiddenIsNotFound(t *testing.T) {
	setup(t)
	wantOK(t, callTool(t, agent, "get_resource", map[string]any{"kind": "Pod", "namespace": "dev", "name": "api"}))
	hidden := wantCode(t, callTool(t, agent, "get_resource", map[string]any{"kind": "Pod", "namespace": "dev", "name": "other"}), CodeNotFound)
	missing := wantCode(t, callTool(t, agent, "get_resource", map[string]any{"kind": "Pod", "namespace": "dev", "name": "nope"}), CodeNotFound)
	strip := func(s string) string { s = s[:strings.Index(s, "(id")]; return strings.ReplaceAll(strings.ReplaceAll(s, "other", "X"), "nope", "X") }
	if strip(hidden) != strip(missing) {
		t.Errorf("hidden and missing differ:\n%s\n%s", hidden, missing)
	}
}

// Events follow their involved object: nothing about the hidden pod or the Secret.
func TestEvents(t *testing.T) {
	setup(t)
	out := wantOK(t, callTool(t, agent, "get_events", map[string]any{"namespace": "dev"}))
	if !strings.Contains(out, "Back-off") {
		t.Errorf("the visible pod's event is missing: %s", out)
	}
	for _, leak := range []string{"hidden by the selector", "secret db mounted"} {
		if strings.Contains(out, leak) {
			t.Errorf("event about a hidden object: %s", out)
		}
	}
	wantCode(t, callTool(t, agent, "get_events", map[string]any{"sinceMinutes": 600}), CodeInvalidArgument)
}

// Layer 1, the RBAC ceiling: the policy allows Deployments in web, RBAC doesn't.
func TestForbiddenByRBAC(t *testing.T) {
	setup(t)
	msg := wantCode(t, callTool(t, agent, "list_resources", map[string]any{"kind": "Deployment", "namespace": "web"}), CodeForbiddenByRBAC)
	if !strings.Contains(msg, "web") {
		t.Errorf("doesn't name the namespace: %s", msg)
	}
	// Fan-out: the refused namespace is skipped, the rest still answers.
	out := wantOK(t, callTool(t, agent, "list_resources", map[string]any{"kind": "Deployment"}))
	if !strings.Contains(out, `"skipped":["web: forbidden_by_rbac"]`) {
		t.Errorf("skipped: %s", out)
	}
}

func TestLogs(t *testing.T) {
	setup(t)
	out := wantOK(t, callTool(t, agent, "get_logs", map[string]any{"namespace": "dev", "pod": "api"}))
	if strings.Contains(out, "hunter2") || !strings.Contains(out, "ready") {
		t.Errorf("logs not scrubbed: %s", out)
	}
	wantCode(t, callTool(t, agent, "get_logs", map[string]any{"namespace": "web", "pod": "web"}), CodeLogsNotAllowed)
	wantCode(t, callTool(t, agent, "get_logs", map[string]any{"namespace": "dev", "pod": "other"}), CodeNotFound)
	wantCode(t, callTool(t, agent, "get_logs", map[string]any{"namespace": "dev", "pod": "api", "container": "sidecar"}), CodeNotFound)
}

func TestSummary(t *testing.T) {
	setup(t)
	out := wantOK(t, callTool(t, agent, "summarize_namespace", map[string]any{"namespace": "dev"}))
	for _, want := range []string{`"Pod":1`, `"ConfigMap":1`, `"name":"api"`} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %s: %s", want, out)
		}
	}
	if strings.Contains(out, `"other"`) {
		t.Errorf("counts a hidden pod: %s", out)
	}
}

// The audit has one line per call with the code, and never any content.
func TestAudit(t *testing.T) {
	setup(t)
	callTool(t, agent, "get_logs", map[string]any{"namespace": "dev", "pod": "api"})
	callTool(t, agent, "list_resources", map[string]any{"kind": "Secret", "namespace": "dev"})
	log := audit.String()
	if strings.Contains(log, "hunter2") || strings.Contains(log, "Back-off") {
		t.Errorf("audit holds content: %s", log)
	}
	var sawLogs, sawRefusal bool
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		var r record
		must(t, json.Unmarshal([]byte(line), &r))
		sawLogs = sawLogs || (r.Tool == "get_logs" && r.Outcome == "ok" && r.Subject != "")
		sawRefusal = sawRefusal || (r.Tool == "list_resources" && r.Outcome == CodeKindNotAllowed)
	}
	if !sawLogs || !sawRefusal {
		t.Errorf("audit lines missing: %s", log)
	}
}

// Revoking the credential: delete the Secret the token is bound to. The
// API server caches a successful token check for about 10 s, so the token
// dies within seconds, not at once: the runbook says so.
func TestRevokeToken(t *testing.T) {
	setup(t)
	must(t, admin.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "temp-binding", Namespace: "agentview"}}))
	tok := token(t, "agentview-client", "agentview", "temp-binding")
	wantOK(t, callTool(t, tok, "whoami_policy", nil))
	must(t, admin.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "temp-binding", Namespace: "agentview"}}))
	deadline := time.Now().Add(30 * time.Second)
	for post(t, "Bearer "+tok) != http.StatusUnauthorized {
		if time.Now().After(deadline) {
			t.Fatal("a token bound to a deleted Secret still works")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Revoking everything: delete the policy. Runs last; it restores the policy.
func TestZRevokePolicy(t *testing.T) {
	setup(t)
	var p avv1.AgentViewPolicy
	must(t, admin.Get(ctx, client.ObjectKey{Name: "agent-default"}, &p))
	must(t, admin.Delete(ctx, &p))
	wantCode(t, callTool(t, agent, "whoami_policy", nil), CodePolicyUnavailable)
	p.ResourceVersion, p.UID = "", ""
	must(t, admin.Create(ctx, &p))
	wantOK(t, callTool(t, agent, "whoami_policy", nil))
}
