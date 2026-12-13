// Package mcpserver is AgentView's MCP server: Streamable HTTP, stateless, one JSON response
// per POST. Every request is authenticated again and every tool call reads
// the policy again, so revoking (delete the policy, or the Secret the token
// is bound to) works on the next call.
//
// The path of one call:
//
//	global limit -> TokenReview (audience agentview) -> per-caller limit and
//	concurrency -> MCP -> tool: read policy, compile, check the subject ->
//	resolve the kind -> read with the operator's SA (uncached) -> for each
//	object: ObjectVisible, View -> size cap -> audit line -> result
package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/time/rate"
	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avv1 "agentview/api/v1alpha1"
	"agentview/internal/policy"
)

// Error codes the agent gets: stable, documented in docs/agentview.md.
// Raw API errors go only to the server log, under the call's id.
const (
	CodeUnauthenticated     = "unauthenticated"
	CodePolicyUnavailable   = "policy_unavailable"
	CodeNotFound            = "not_found"
	CodeKindNotAllowed      = "kind_not_allowed"
	CodeNamespaceNotAllowed = "namespace_not_allowed"
	CodeLogsNotAllowed      = "logs_not_allowed"
	CodeNoSafeView          = "no_safe_view"
	CodeForbiddenByRBAC     = "forbidden_by_rbac"
	CodeInvalidArgument     = "invalid_argument"
	CodeLimit               = "limit"
	CodeUpstream            = "upstream_error"
)

// Limits (docs/agentview.md, "Limits").
const (
	globalRate     = 20 // requests/s for the whole server, before TokenReview
	callerRate     = 10 // requests/s per caller, after it
	callerBurst    = 20
	maxConcurrent  = 4
	callTimeout    = 10 * time.Second // shared by every read one call fans out to
	reviewTimeout  = 5 * time.Second
	maxItems       = 200
	maxResponse    = 512 << 10
	maxEventWindow = 60 // minutes
)

// ErrUnauthenticated: the token is not valid for this audience.
var ErrUnauthenticated = errors.New("token not valid for this audience")

// Reviewer turns a bearer token into a username, or ErrUnauthenticated.
type Reviewer func(ctx context.Context, token string) (username string, err error)

// LogStreamer opens a pod's log stream (pods/log isn't reachable through the
// controller-runtime client).
type LogStreamer func(ctx context.Context, namespace, pod string, opts *corev1.PodLogOptions) (io.ReadCloser, error)

// The operator's rights for this package (config/rbac/role.yaml).
// +kubebuilder:rbac:groups=authentication.k8s.io,resources=tokenreviews,verbs=create

// TokenReviewer asks the API server whether the token is valid *for this
// audience* (D2). A token minted for the API server, or for another
// service, doesn't pass: the audience is the agent's credential scope.
func TokenReviewer(c client.Client, audience string) Reviewer {
	return func(ctx context.Context, token string) (string, error) {
		tr := &authnv1.TokenReview{Spec: authnv1.TokenReviewSpec{Token: token, Audiences: []string{audience}}}
		if err := c.Create(ctx, tr); err != nil {
			return "", err
		}
		st := tr.Status
		if !st.Authenticated || st.Error != "" || !contains(st.Audiences, audience) {
			return "", ErrUnauthenticated
		}
		return st.User.Username, nil
	}
}

// KubeLogs reads logs through the API server (the kubelet is never called directly).
func KubeLogs(cs kubernetes.Interface) LogStreamer {
	return func(ctx context.Context, ns, pod string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
		return cs.CoreV1().Pods(ns).GetLogs(pod, opts).Stream(ctx)
	}
}

// Config is what the server needs. Reader must be uncached
// (mgr.GetAPIReader()): no cluster-wide watches, get and list only (D8).
type Config struct {
	Reader     client.Reader
	Mapper     meta.RESTMapper
	Review     Reviewer
	Logs       LogStreamer
	PolicyName string
	Audit      io.Writer // one JSON line per call
	Log        logr.Logger
}

// Server is the MCP server with its HTTP middleware.
type Server struct {
	cfg     Config
	mcp     *mcp.Server
	global  *rate.Limiter
	mu      sync.Mutex
	callers map[string]*rate.Limiter
	slots   chan struct{}
	auditMu sync.Mutex
}

// New builds the server and registers the tools.
func New(cfg Config) *Server {
	s := &Server{
		cfg:     cfg,
		mcp:     mcp.NewServer(&mcp.Implementation{Name: "agentview", Version: "v1alpha1"}, nil),
		global:  rate.NewLimiter(globalRate, globalRate),
		callers: map[string]*rate.Limiter{},
		slots:   make(chan struct{}, maxConcurrent),
	}
	s.addTools()
	return s
}

type userKey struct{}

// Handler serves MCP at /mcp. Stateless: no session survives between
// requests, so each POST is authenticated on its own.
func (s *Server) Handler() http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s.mcp },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	// The SDK's middleware puts the identity where tool handlers find it
	// (req.Extra.TokenInfo). The token was already reviewed by authenticate;
	// this only passes its result on.
	passOn := auth.RequireBearerToken(func(ctx context.Context, _ string, _ *http.Request) (*auth.TokenInfo, error) {
		user, _ := ctx.Value(userKey{}).(string)
		if user == "" {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: user}, nil
	}, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})

	mux := http.NewServeMux()
	mux.Handle("/mcp", s.limitGlobal(s.authenticate(s.limitCaller(passOn(mcpHandler)))))
	return mux
}

// limitGlobal runs before TokenReview, so a flood of bad tokens can't
// turn into a flood of TokenReviews against the API server.
func (s *Server) limitGlobal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.global.Allow() {
			s.httpError(w, http.StatusTooManyRequests, "", CodeLimit, "server busy")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			s.httpError(w, http.StatusUnauthorized, "", CodeUnauthenticated, "no bearer token")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), reviewTimeout)
		user, err := s.cfg.Review(ctx, token)
		cancel()
		switch {
		case errors.Is(err, ErrUnauthenticated):
			s.httpError(w, http.StatusUnauthorized, "", CodeUnauthenticated, "invalid token")
			return
		case err != nil:
			// Fail closed: can't verify means no access.
			id := s.httpError(w, http.StatusServiceUnavailable, "", CodePolicyUnavailable, "cannot verify the token")
			s.cfg.Log.Error(err, "TokenReview", "id", id)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	})
}

func (s *Server) limitCaller(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := r.Context().Value(userKey{}).(string)
		s.mu.Lock()
		l, ok := s.callers[user]
		if !ok {
			// Only users with a token for this audience get here, so the
			// map stays tiny (one caller in v1).
			l = rate.NewLimiter(callerRate, callerBurst)
			s.callers[user] = l
		}
		s.mu.Unlock()
		if !l.Allow() {
			s.httpError(w, http.StatusTooManyRequests, user, CodeLimit, "too many requests")
			return
		}
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		default:
			s.httpError(w, http.StatusTooManyRequests, user, CodeLimit, "too many calls at once")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// httpError answers a refused HTTP request and audits it.
func (s *Server) httpError(w http.ResponseWriter, status int, subject, code, msg string) string {
	id := newID()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": msg, "id": id})
	s.audit(&record{ID: id, Subject: subject, Tool: "-", Outcome: code})
	return id
}

// ToolError is what the agent sees when a call fails: a stable code, a
// short message written by us (never a raw API error) and the call's id.
type ToolError struct{ Code, Message, ID string }

func (e *ToolError) Error() string {
	return fmt.Sprintf("%s: %s (id %s)", e.Code, e.Message, e.ID)
}

func fail(code, format string, a ...any) *ToolError {
	return &ToolError{Code: code, Message: fmt.Sprintf(format, a...)}
}

// record is one audit line. Fixed schema: no label selector values, no
// object or log contents, no raw errors, no headers.
type record struct {
	TS        string `json:"ts"`
	ID        string `json:"id"`
	Subject   string `json:"subject"`
	Tool      string `json:"tool"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Objects   int    `json:"objects"`
	Truncated bool   `json:"truncated"`
	Outcome   string `json:"outcome"`
	MS        int64  `json:"ms"`
}

func (s *Server) audit(r *record) {
	if s.cfg.Audit == nil {
		return
	}
	r.TS = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(r)
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	_, _ = s.cfg.Audit.Write(append(b, '\n'))
}

// loadPolicy reads the served policy live (D3) and fails closed.
func (s *Server) loadPolicy(ctx context.Context) (*policy.Compiled, error) {
	var p avv1.AgentViewPolicy
	if err := s.cfg.Reader.Get(ctx, client.ObjectKey{Name: s.cfg.PolicyName}, &p); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fail(CodePolicyUnavailable, "no policy %q: access is revoked", s.cfg.PolicyName)
		}
		return nil, fmt.Errorf("%w: read policy: %w", errPolicy, err)
	}
	c, err := policy.Compile(&p)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPolicy, err)
	}
	return c, nil
}

var errPolicy = errors.New("policy unavailable")

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
