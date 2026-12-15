package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/pool"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "satelle-server-2:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		dir             string
		listen          string
		credentialsPath string
		tlsCert         string
		tlsKey          string
		testRunner      string
	)
	flag.StringVar(&dir, "dir", "", "existing factory authority directory")
	flag.StringVar(&listen, "listen", "127.0.0.1:27652", "address to listen on")
	flag.StringVar(&credentialsPath, "credentials", "", "JSON file containing actor-token credentials")
	flag.StringVar(&tlsCert, "tls-cert", "", "TLS certificate for remote serving")
	flag.StringVar(&tlsKey, "tls-key", "", "TLS key for remote serving")
	flag.StringVar(&testRunner, "test-runner", "", "trusted test runner executable")
	flag.Parse()

	if dir == "" {
		return errors.New("-dir is required")
	}
	if credentialsPath == "" {
		return errors.New("-credentials is required")
	}
	if (tlsCert == "") != (tlsKey == "") {
		return errors.New("-tls-cert and -tls-key must be supplied together")
	}
	if tlsCert == "" && !plainHTTPAllowedListen(listen) {
		return fmt.Errorf("refusing to serve non-loopback address %q without TLS", listen)
	}

	authorityDir, err := existingAuthorityDir(dir)
	if err != nil {
		return err
	}
	credentials, err := loadCredentials(credentialsPath)
	if err != nil {
		return err
	}
	handler, err := newHandler(authorityDir, credentials, testRunner)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              listen,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	if tlsCert != "" {
		return server.ListenAndServeTLS(tlsCert, tlsKey)
	}
	return server.ListenAndServe()
}

func newHandler(dir string, credentials map[string]string, testRunner string) (http.Handler, error) {
	f, err := factory.Open(dir)
	if err != nil {
		return nil, err
	}
	state, err := f.Snapshot()
	if err != nil {
		return nil, err
	}
	if state.Blank {
		return nil, errors.New("commission the authority locally before serving it")
	}
	for actor := range credentials {
		if _, ok := state.Authority[actor]; !ok {
			return nil, fmt.Errorf("credential actor %q is not registered at this authority", actor)
		}
	}
	if testRunner != "" {
		if !filepath.IsAbs(testRunner) {
			return nil, errors.New("-test-runner must be an absolute path")
		}
		f.Runner = factory.ExecRunner(testRunner)
	}
	mux := http.NewServeMux()
	// Cheap liveness only. Readiness is an authenticated snapshot, never a
	// public endpoint that reads or reports factory state.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/", pool.NewHandler(f, pool.WithCredentials(credentials)))
	return mux, nil
}

func existingAuthorityDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	state := filepath.Join(abs, "state.json")
	if _, err := os.Stat(state); err != nil {
		return "", fmt.Errorf("authority state %s is required: %w", state, err)
	}
	return abs, nil
}

func loadCredentials(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var credentials map[string]string
	if err := json.Unmarshal(data, &credentials); err != nil {
		return nil, err
	}
	if len(credentials) == 0 {
		return nil, errors.New("credentials file is empty")
	}
	seen := map[string]bool{}
	for actor, token := range credentials {
		if strings.TrimSpace(actor) == "" || strings.Contains(actor, ":") {
			return nil, errors.New("credentials file contains an invalid actor")
		}
		if token == "" || strings.TrimSpace(token) != token || seen[token] {
			return nil, fmt.Errorf("credential for %q must be distinct, nonempty and trimmed", actor)
		}
		seen[token] = true
	}
	return credentials, nil
}

func plainHTTPAllowedListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
