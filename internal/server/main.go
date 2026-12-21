package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Main runs the MCP server until SIGTERM or SIGINT and returns the process exit code. Arguments
// are ignored: everything comes from the environment (see Config). The
// TCP listener on PORT is what the readiness probe checks.
func Main(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("usage: kfactory mcp-server\n\nTakes no arguments; configured by environment variables.")
		return 0
	}
	log := &logger{w: os.Stderr}
	cfg, err := ConfigFromEnv(os.LookupEnv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kfactory mcp-server:", err)
		return 1
	}
	kube, err := newClientKube(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kfactory mcp-server: Kubernetes client:", err)
		return 1
	}
	s := newServer(cfg, log, kube, newJWKSVerifier(cfg).Subject, httpGitHub(cfg))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	ln, err := net.Listen("tcp", net.JoinHostPort("0.0.0.0", strconv.Itoa(cfg.Port)))
	if err != nil {
		fmt.Fprintln(os.Stderr, "kfactory mcp-server:", err)
		return 1
	}
	go s.resyncLoop(ctx)
	log.info("sessions from kfactory Agents and the definition from the ConfigMap kfactory-definition in namespace "+
		"%s for %s, read every %ds; Actor JWTs verified against %s", cfg.Namespace, strings.Join(cfg.Repos, ", "), int(cfg.Resync/time.Second), cfg.JWKSURL)
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	log.info("listening on 0.0.0.0:%d", cfg.Port)
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "kfactory mcp-server:", err)
			return 1
		}
	case <-ctx.Done():
		log.info("shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			fmt.Fprintln(os.Stderr, "kfactory mcp-server: shutdown:", err)
			return 1
		}
	}
	return 0
}
