// The AgentView binary: one controller-runtime manager running the policy
// reconciler and the MCP server as a second runnable.
// One process, one replica (D1).
package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"os"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	avv1 "agentview/api/v1alpha1"
	"agentview/internal/controller"
	"agentview/internal/mcpserver"
)

func main() {
	var probeAddr, mcpAddr, policyName, audience string
	var leaderElect bool
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "liveness/readiness endpoint")
	flag.BoolVar(&leaderElect, "leader-elect", false, "leader election; v1 runs one replica (D1)")
	flag.StringVar(&mcpAddr, "mcp-bind-address", ":8080", "the MCP endpoint (/mcp)")
	flag.StringVar(&audience, "audience", "agentview", "the audience client tokens must be minted for (D2)")
	flag.StringVar(&policyName, "policy", "agent-default", "the only AgentViewPolicy this server serves (D3)")
	opts := zap.Options{}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	log := ctrl.Log.WithName("setup")

	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(avv1.AddToScheme(scheme))

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"}, // no metrics in v1
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         leaderElect,
		LeaderElectionID:       "agentview.homelab.dev",
	})
	if err != nil {
		log.Error(err, "manager")
		os.Exit(1)
	}
	if err := (&controller.Reconciler{
		Client:     mgr.GetClient(),
		Mapper:     mgr.GetRESTMapper(),
		PolicyName: policyName,
	}).SetupWithManager(mgr); err != nil {
		log.Error(err, "reconciler")
		os.Exit(1)
	}
	cs, err := kubernetes.NewForConfig(mgr.GetConfig())
	if err != nil {
		log.Error(err, "clientset")
		os.Exit(1)
	}
	srv := mcpserver.New(mcpserver.Config{
		Reader:     mgr.GetAPIReader(), // uncached: get and list only, no watches on workloads (D8)
		Mapper:     mgr.GetRESTMapper(),
		Review:     mcpserver.TokenReviewer(mgr.GetClient(), audience),
		Logs:       mcpserver.KubeLogs(cs),
		PolicyName: policyName,
		Audit:      os.Stdout,
		Log:        ctrl.Log.WithName("mcp"),
	})
	httpSrv := &http.Server{Addr: mcpAddr, Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
	utilruntime.Must(mgr.Add(serve(httpSrv)))
	utilruntime.Must(mgr.AddHealthzCheck("healthz", healthz.Ping))
	utilruntime.Must(mgr.AddReadyzCheck("readyz", healthz.Ping))

	log.Info("starting manager", "policy", policyName)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		log.Error(err, "manager stopped")
		os.Exit(1)
	}
}

// serve runs the MCP HTTP server until the manager stops, then drains it.
func serve(srv *http.Server) manager.RunnableFunc {
	return func(ctx context.Context) error {
		errc := make(chan error, 1)
		go func() { errc <- srv.ListenAndServe() }()
		select {
		case err := <-errc:
			return err
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		}
	}
}
