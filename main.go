package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed web/*
var assets embed.FS

type runner func(context.Context, ...string) ([]byte, error)

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func validNamespace(name string) bool {
	return len(name) <= 63 && dnsLabel.MatchString(name)
}

func validPod(name string) bool {
	if len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) > 63 || !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func kubectl(kubeContext string) runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		if kubeContext != "" {
			args = append([]string{"--context=" + kubeContext}, args...)
		}
		cmd := exec.CommandContext(ctx, "kubectl", args...)
		cmd.WaitDelay = 2 * time.Second
		out, err := cmd.Output()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if detail := strings.TrimSpace(string(exit.Stderr)); detail != "" {
				return nil, fmt.Errorf("kubectl: %s", detail)
			}
		}
		return out, err
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeClusterError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func listPodNames(ctx context.Context, run runner, namespace string) ([]string, error) {
	data, err := run(ctx, "get", "pods", "--namespace="+namespace, "--output=custom-columns=NAME:.metadata.name", "--no-headers")
	if err != nil {
		return nil, fmt.Errorf("list pods in %s: %w", namespace, err)
	}
	names := strings.Fields(string(data))
	for _, name := range names {
		if !validPod(name) {
			return nil, fmt.Errorf("list pods in %s: unexpected kubectl output", namespace)
		}
	}
	slices.Sort(names)
	return names, nil
}

func handler(host string, run runner) http.Handler {
	web, err := fs.Sub(assets, "web")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(web))
	mux.HandleFunc("GET /api/demo", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, demoReport())
	})
	mux.HandleFunc("GET /api/pods", func(w http.ResponseWriter, r *http.Request) {
		namespace := r.URL.Query().Get("namespace")
		if !validNamespace(namespace) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter a valid Kubernetes namespace."})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		names, err := listPodNames(ctx, run, namespace)
		if err != nil {
			writeClusterError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string][]string{"pods": names})
	})
	mux.HandleFunc("GET /api/autopsy", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		namespace, name := query.Get("namespace"), query.Get("pod")
		if !validNamespace(namespace) || !validPod(name) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter a valid Kubernetes namespace and pod name."})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		result, err := inspect(ctx, run, namespace, name, query.Get("logs") == "true")
		if err != nil {
			writeClusterError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if r.Host != host {
			http.Error(w, "Unexpected Host header", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			site, origin := r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Origin")
			if (site != "" && site != "same-origin" && site != "none") || (origin != "" && origin != "http://"+host) {
				http.Error(w, "Cross-origin request denied", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func main() {
	port := flag.Int("port", 8080, "HTTP port (0 picks an available port)")
	kubeContext := flag.String("context", "", "kubectl context (defaults to the active context)")
	flag.Parse()

	bind := "127.0.0.1"
	if os.Getenv("POD_AUTOPSY_CONTAINER") == "1" {
		bind = "0.0.0.0"
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", bind, *port))
	if err != nil {
		log.Fatal(err)
	}
	host := fmt.Sprintf("127.0.0.1:%d", listener.Addr().(*net.TCPAddr).Port)
	server := &http.Server{
		Handler:           handler(host, kubectl(*kubeContext)),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Pod Autopsy is listening at http://%s", host)
	log.Fatal(server.Serve(listener))
}
