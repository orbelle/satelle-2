package serverload

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
)

const (
	namespace  = "load"
	ownerEmail = "bob@example.com"
)

type Tokens struct {
	Owner  string
	Driver string
}

type Stack struct {
	URL         string
	PostgresURL string
	Tokens      Tokens
	NanoCPUs    int64
	MemoryLimit int64

	network  string
	postgres string
	bucket   string
	server   string
	cgroup   string
	remove   []func()
	proxy    *http.Server

	mu       sync.Mutex
	peak     int64
	ooms     int
	sampled  int
	misses   int
	miss     string
	stopped  chan struct{}
	sampling sync.WaitGroup
}

func Build(ctx context.Context, out, commit string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false",
		"-ldflags", "-X main.Commit="+commit, "-o", out, "github.com/orbelle/satelle/v2/internal/serverload/oldserver")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build satelle-server: %v\n%s", err, b)
	}
	return nil
}

// buildBucket builds the harness's S3-compatible bucket (s3bucket) for the
// docker image the stack runs it in.
func buildBucket(ctx context.Context, out string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-o", out, "github.com/orbelle/satelle/v2/internal/serverload/s3bucket")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build s3bucket: %v\n%s", err, b)
	}
	return nil
}

// Bucket is the name satelle-server's blob bucket has in the stack.
const Bucket = "satelle-load"

// startBucket runs s3bucket on the stack's network, as the bucket beside
// satelle-server, which keeps no local data, and waits until it listens.
func (s *Stack) startBucket(ctx context.Context, name, bin string) error {
	bucketBin := filepath.Join(filepath.Dir(bin), "s3bucket")
	if err := buildBucket(ctx, bucketBin); err != nil {
		return err
	}
	var err error
	if s.bucket, err = s.run(ctx, name+"-bucket", "--network", name,
		"-v", bucketBin+":/s3bucket:ro", "--entrypoint", "/s3bucket", pgtest.Image); err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if logs, _ := dockerLogs(ctx, s.bucket); strings.Contains(logs, "s3bucket listening") {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the harness's bucket did not start listening in 30s%s", report(ctx, s.bucket))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func Start(ctx context.Context, bin string, l Limits) (_ *Stack, err error) {
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, fmt.Errorf("the server load test runs satelle-server and Postgres in docker: %w", err)
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	name := "satelle-load-" + hex.EncodeToString(b[:])
	password := hex.EncodeToString(b[:]) + "pw"
	s := &Stack{stopped: make(chan struct{})}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	if _, err := docker(ctx, "network", "create", name); err != nil {
		return nil, err
	}
	s.network = name
	if s.postgres, err = s.run(ctx, name+"-postgres", append([]string{"--network", name, "--label", "satelle-test-postgres=1",
		"--tmpfs", pgtest.DataMount, "-e", "POSTGRES_PASSWORD=" + password, "-p", "127.0.0.1::5432", pgtest.Image}, pgtest.Settings...)...); err != nil {
		return nil, err
	}
	pgAddr, err := published(ctx, s.postgres, "5432")
	if err != nil {
		return nil, err
	}
	s.PostgresURL = fmt.Sprintf("postgres://postgres:%s@%s/postgres?sslmode=disable", password, pgAddr)
	if err := awaitPostgres(ctx, s.PostgresURL); err != nil {
		return nil, err
	}
	if s.Tokens, err = mintTokens(ctx, s.PostgresURL); err != nil {
		return nil, err
	}
	if err := s.startBucket(ctx, name, bin); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s.URL = "http://" + ln.Addr().String()
	internal := fmt.Sprintf("postgres://postgres:%s@%s-postgres:5432/postgres?sslmode=disable", password, name)
	if s.server, err = s.run(ctx, name+"-server", "--network", name,
		"--cpus", strconv.FormatFloat(l.CPUs, 'f', -1, 64), "--memory", strconv.FormatInt(l.Memory, 10), "--memory-swap", strconv.FormatInt(l.Memory, 10),
		"-e", "GOMAXPROCS=1",
		"-v", bin+":/satelle-server:ro", "-p", "127.0.0.1::8080",
		"-e", "SATELLE_SERVER_BASE_URL="+s.URL,
		"-e", "SATELLE_SERVER_OIDC_ISSUER=https://issuer.invalid",
		"-e", "SATELLE_SERVER_OIDC_CLIENT_ID=load",
		"-e", "SATELLE_SERVER_OIDC_CLIENT_SECRET=load",
		"-e", "SATELLE_SERVER_OIDC_NAMESPACE="+namespace,
		"-e", "SATELLE_SERVER_OWNER_EMAIL="+ownerEmail,
		"-e", "SATELLE_SERVER_OWNER_PRINCIPAL="+Owner,
		"-e", server.DatabaseURLSetting+"="+internal,
		// satelle-server keeps no local data: its blobs are in the bucket
		// beside it, which checks no key.
		"-e", server.BlobBucketSetting+"="+Bucket,
		"-e", "SATELLE_SERVER_BLOB_ENDPOINT=http://"+name+"-bucket:9000",
		"-e", "AWS_ACCESS_KEY_ID=load", "-e", "AWS_SECRET_ACCESS_KEY=load", "-e", "AWS_REGION=auto",
		"--entrypoint", "/satelle-server", pgtest.Image,
		"serve", "--behind-proxy", "--addr", "private:8080"); err != nil {
		ln.Close()
		return nil, err
	}
	limits, err := docker(ctx, "inspect", "-f", "{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}}", s.server)
	if err != nil {
		ln.Close()
		return nil, err
	}
	if _, err := fmt.Sscan(limits, &s.NanoCPUs, &s.MemoryLimit); err != nil {
		ln.Close()
		return nil, fmt.Errorf("docker inspect limits %q: %w", limits, err)
	}
	serverAddr, err := published(ctx, s.server, "8080")
	if err != nil {
		ln.Close()
		return nil, err
	}
	target := &url.URL{Scheme: "http", Host: serverAddr}
	proxy := &httputil.ReverseProxy{Director: func(r *http.Request) {
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		r.Header.Set("X-Forwarded-Proto", "https")
	}}
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	s.proxy = &http.Server{Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	go s.proxy.Serve(ln)
	if err := s.awaitHealthy(ctx, "http://"+serverAddr+"/healthz"); err != nil {
		return nil, fmt.Errorf("%w%s", err, report(ctx, s.server))
	}
	s.cgroup = hostCgroup(ctx, s.server)
	s.sampling.Add(1)
	go s.sample()
	return s, nil
}

func hostCgroup(ctx context.Context, container string) string {
	pid, err := docker(ctx, "inspect", "-f", "{{.State.Pid}}", container)
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join("/proc", pid, "cgroup"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rel, ok := strings.CutPrefix(line, "0::"); ok && rel != "/" {
			dir := filepath.Join("/sys/fs/cgroup", rel)
			if _, err := os.Stat(filepath.Join(dir, "memory.stat")); err == nil {
				return dir
			}
		}
	}
	return ""
}

func (s *Stack) awaitHealthy(ctx context.Context, health string) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, health, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if state, _ := docker(ctx, "inspect", "-f", "{{.State.Running}}", s.server); state == "false" {
			return fmt.Errorf("satelle-server exited at start:\n%s", s.Logs())
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("satelle-server did not answer %s within 2m: %v\n%s", health, err, s.Logs())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func mintTokens(ctx context.Context, pgURL string) (Tokens, error) {
	store, err := auth.OpenPostgres(ctx, pgURL, func(string, ...any) {})
	if err != nil {
		return Tokens{}, err
	}
	defer store.Close()
	a, err := store.SaveAccount(auth.Account{Namespace: namespace, Subject: "sub-" + Owner, Email: ownerEmail, EmailVerified: true})
	if err != nil {
		return Tokens{}, err
	}
	if bound, err := store.BindOwner(a.Key(), Owner); err != nil || !bound {
		return Tokens{}, fmt.Errorf("bind the owner: bound %v: %v", bound, err)
	}
	var t Tokens
	if t.Owner, err = store.IssueToken(a.Key(), auth.KindPerson, 24*time.Hour); err != nil {
		return Tokens{}, err
	}
	if t.Driver, err = store.IssueDeviceToken(a.Key(), Driver, "load-host", 24*time.Hour); err != nil {
		return Tokens{}, err
	}
	return t, nil
}

func awaitPostgres(ctx context.Context, u string) error {
	deadline := time.Now().Add(90 * time.Second)
	for {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := pgx.Connect(c, u)
		if err == nil {
			err = conn.Ping(c)
			conn.Close(c)
		}
		cancel()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("postgres did not accept connections within 90s: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func published(ctx context.Context, container, port string) (string, error) {
	out, err := docker(ctx, "port", container, port+"/tcp")
	if err != nil {
		// A container that stopped publishes nothing: say why it stopped.
		return "", fmt.Errorf("%w%s", err, report(ctx, container))
	}
	for _, line := range strings.Split(out, "\n") {
		if addr := strings.TrimSpace(line); strings.HasPrefix(addr, "127.0.0.1:") {
			return addr, nil
		}
	}
	return "", fmt.Errorf("container %.12s publishes port %s on no loopback address: %q", container, port, out)
}

type Memory struct {
	Peak     int64
	OOMKills int
	Samples  int
	Misses   int
	Miss     string
}

func (s *Stack) Memory() Memory {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Memory{Peak: s.peak, OOMKills: s.ooms, Samples: s.sampled, Misses: s.misses, Miss: s.miss}
}

func (s *Stack) sample() {
	defer s.sampling.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		s.read()
		select {
		case <-s.stopped:
			return
		case <-tick.C:
		}
	}
}

func (s *Stack) read() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := s.cgroupFiles(ctx)
	if err != nil {
		killed, _ := docker(ctx, "inspect", "-f", "{{.State.OOMKilled}}", s.server)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.misses, s.miss = s.misses+1, err.Error()
		if killed == "true" {
			s.ooms = max(s.ooms, 1)
		}
		return
	}
	anon, kills := cgroupMemory(out)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peak, s.ooms, s.sampled = max(s.peak, anon), max(s.ooms, kills), s.sampled+1
}

func (s *Stack) cgroupFiles(ctx context.Context) (string, error) {
	if s.cgroup == "" {
		return docker(ctx, "exec", s.server, "cat", "/sys/fs/cgroup/memory.stat", "/sys/fs/cgroup/memory.events")
	}
	var out strings.Builder
	for _, name := range []string{"memory.stat", "memory.events"} {
		b, err := os.ReadFile(filepath.Join(s.cgroup, name))
		if err != nil {
			return "", err
		}
		out.Write(b)
	}
	return out.String(), nil
}

func cgroupMemory(stat string) (anon int64, kills int) {
	sc := bufio.NewScanner(strings.NewReader(stat))
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "anon":
			anon = n
		case "oom_kill":
			kills = int(n)
		}
	}
	return anon, kills
}

func (s *Stack) Running(ctx context.Context) bool {
	state, err := docker(ctx, "inspect", "-f", "{{.State.Running}}", s.server)
	return err == nil && state == "true"
}

func (s *Stack) Logs() string {
	if s.server == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "logs", "--tail", "200", s.server)
	b, _ := cmd.CombinedOutput()
	return string(b)
}

func (s *Stack) run(ctx context.Context, name string, args ...string) (string, error) {
	for attempt := 1; ; attempt++ {
		id, remove, err := pgtest.Run(ctx, name, args...)
		if err == nil {
			s.remove = append(s.remove, remove)
			return id, nil
		}
		if attempt >= 8 || !pgtest.PortCollision(err.Error()) || ctx.Err() != nil {
			return "", err
		}
		time.Sleep(time.Duration(attempt) * 100 * time.Millisecond)
	}
}

func (s *Stack) Close() {
	select {
	case <-s.stopped:
	default:
		close(s.stopped)
	}
	s.sampling.Wait()
	if s.proxy != nil {
		s.proxy.Close()
	}
	for _, remove := range slices.Backward(s.remove) {
		remove()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if s.network != "" {
		_, _ = docker(ctx, "network", "rm", s.network)
	}
}

// report is a container's state and the end of its log, for an error that
// a container which stopped or never came up would otherwise leave bare.
func report(ctx context.Context, container string) string {
	state, err := docker(ctx, "inspect", "-f", "status={{.State.Status}} exit={{.State.ExitCode}} oom={{.State.OOMKilled}} error={{.State.Error}}", container)
	if err != nil {
		state = "not inspected: " + err.Error()
	}
	logs, err := dockerLogs(ctx, container)
	if err != nil {
		logs = "not read: " + err.Error()
	}
	return fmt.Sprintf("\ncontainer %.12s: %s\nits log (last 40 lines):\n%s", container, state, logs)
}

// dockerLogs is the last 40 lines a container wrote, stdout and stderr.
func dockerLogs(ctx context.Context, container string) (string, error) {
	b, err := exec.CommandContext(ctx, "docker", "logs", "--tail", "40", container).CombinedOutput()
	return strings.TrimSpace(string(b)), err
}

func docker(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (s *Stack) CPU(ctx context.Context) (time.Duration, error) {
	var stat string
	if s.cgroup != "" {
		b, err := os.ReadFile(filepath.Join(s.cgroup, "cpu.stat"))
		if err != nil {
			return 0, err
		}
		stat = string(b)
	} else {
		out, err := docker(ctx, "exec", s.server, "cat", "/sys/fs/cgroup/cpu.stat")
		if err != nil {
			return 0, err
		}
		stat = out
	}
	return cgroupCPU(stat)
}

func cgroupCPU(stat string) (time.Duration, error) {
	sc := bufio.NewScanner(strings.NewReader(stat))
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), " ")
		if ok && key == "usage_usec" {
			n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil {
				return 0, fmt.Errorf("cpu.stat usage_usec %q: %w", value, err)
			}
			return time.Duration(n) * time.Microsecond, nil
		}
	}
	return 0, errors.New("cpu.stat names no usage_usec")
}
