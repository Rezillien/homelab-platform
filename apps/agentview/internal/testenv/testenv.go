// Package testenv starts envtest: a real kube-apiserver and etcd, no kubelet,
// no controller-manager. Objects are stored and validated (OpenAPI schema
// and CEL) as in a real cluster, but no pod ever runs.
package testenv

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	avv1 "agentview/api/v1alpha1"
)

// Scheme knows the built-in types, CRDs and AgentViewPolicy.
var Scheme = k8sruntime.NewScheme()

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(Scheme))
	utilruntime.Must(apiextensionsv1.AddToScheme(Scheme))
	utilruntime.Must(avv1.AddToScheme(Scheme))
}

// ErrNoAssets: KUBEBUILDER_ASSETS isn't set, so there's no API server to start.
var ErrNoAssets = errors.New("KUBEBUILDER_ASSETS is not set: run the tests with `make test` (ARGS='-run X ./api/...' to narrow)")

// env is the running environment, for User.
var env *envtest.Environment

// User adds a user that authenticates with a client certificate and has
// no rights beyond what every authenticated user gets (system:basic-user:
// SelfSubjectAccessReview, SelfSubjectRulesReview). Grant the rest with
// RBAC objects in the test. envtest's API server runs with RBAC on, so
// the user is refused like in a real cluster.
func User(name string) (*rest.Config, error) {
	u, err := env.AddUser(envtest.User{Name: name}, nil)
	if err != nil {
		return nil, err
	}
	return u.Config(), nil
}

// Start launches the API server with the CRD from config/crd/bases.
func Start() (cfg *rest.Config, c client.Client, stop func() error, err error) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		return nil, nil, nil, ErrNoAssets
	}
	_, here, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(here), "..", "..")
	env = &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join(root, "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err = env.Start()
	if err != nil {
		return nil, nil, nil, err
	}
	c, err = client.New(cfg, client.Options{Scheme: Scheme})
	if err != nil {
		_ = env.Stop()
		return nil, nil, nil, err
	}
	return cfg, c, env.Stop, nil
}

// Main is a TestMain for packages that need the API server. Without the
// envtest binaries the package is skipped (a plain `go test ./...`, the
// local `make check`), except under CHECK_STRICT=1 (CI), where it fails.
func Main(m *testing.M, set func(cfg *rest.Config, c client.Client)) {
	cfg, c, stop, err := Start()
	if errors.Is(err, ErrNoAssets) && os.Getenv("CHECK_STRICT") != "1" {
		fmt.Fprintln(os.Stderr, "SKIP envtest:", err)
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	set(cfg, c)
	code := m.Run()
	_ = stop()
	os.Exit(code)
}
