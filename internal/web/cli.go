// Package web serves a read-only dashboard for a kfactory namespace.
package web

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
)

// Options selects the cluster data and optional session links.
type Options struct {
	Kubeconfig, Context, Namespace, KagentURL string
	ClusterService                            bool
}

type cliOptions struct {
	Options
	port int
}

// Flags describes the command without connecting to the cluster.
func Flags() *flag.FlagSet { return new(cliOptions).flags(io.Discard) }

func (o *cliOptions) flags(stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("kfactory web", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.Kubeconfig, "kubeconfig", "", "path to a kubeconfig (default: standard Kubernetes loading rules)")
	fs.StringVar(&o.Context, "context", "", "kubeconfig context (default: current context)")
	fs.StringVar(&o.Namespace, "namespace", "kfactory", "namespace to watch")
	fs.StringVar(&o.KagentURL, "kagent-url", "", "HTTP or HTTPS base URL of the kagent UI for session links")
	fs.BoolVar(&o.ClusterService, "cluster-service", false, "use only in-cluster credentials in the dashboard pod")
	fs.IntVar(&o.port, "port", 8080, "HTTP port on 127.0.0.1")
	return fs
}

func (o *cliOptions) parse(args []string, stderr io.Writer) error {
	fs := o.flags(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.ClusterService {
		var conflict bool
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "context" || f.Name == "kubeconfig" {
				conflict = true
			}
		})
		if conflict {
			return errors.New("--cluster-service cannot be combined with --context or --kubeconfig")
		}
	}
	if o.port < 1 || o.port > 65535 {
		return errors.New("--port must be between 1 and 65535")
	}
	if len(validation.IsDNS1123Label(o.Namespace)) != 0 {
		return errors.New("--namespace must be a Kubernetes namespace name")
	}
	if o.KagentURL != "" {
		u, err := url.Parse(o.KagentURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || strings.ContainsAny(o.KagentURL, "?#\\") {
			return errors.New("--kagent-url must be an HTTP or HTTPS base URL without credentials, query or fragment")
		}
		o.KagentURL = strings.TrimRight(u.String(), "/")
	}
	return nil
}

// Main runs the dashboard until interrupted.
func Main(args []string) int {
	var o cliOptions
	if err := o.parse(args, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(os.Stderr, "kfactory web: %v\n", err)
		return 2
	}
	const host = "127.0.0.1"
	if o.ClusterService {
		o.Context = "in-cluster"
		if _, err := rest.InClusterConfig(); err != nil {
			fmt.Fprintln(os.Stderr, "kfactory web: --cluster-service requires in-cluster Kubernetes credentials")
			return 1
		}
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", host, o.port))
	if err != nil {
		fmt.Fprintf(os.Stderr, "kfactory web: %v\n", err)
		return 1
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(os.Stdout, "kfactory web: http://%s/ (namespace %s)\n", listener.Addr(), o.Namespace)
	if err := Serve(ctx, listener, o.Options); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "kfactory web: %v\n", err)
		return 1
	}
	return 0
}
