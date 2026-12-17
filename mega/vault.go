package mega

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const commandTimeout = 10 * time.Minute

// Vault is a handle on one public Mega link. It owns the megatools binary and
// spawns every child process itself; callers only see entries.
type Vault struct {
	url     string
	bin     string
	version string

	minInterval time.Duration // pacing between child processes
	limitSpeed  int           // KiB/s passed to megatools --limit-speed (0 = off)

	runMu   sync.Mutex // serializes children and enforces pacing
	lastRun time.Time

	cacheMu sync.RWMutex
	entries []Entry
	fetched bool
}

// Option customizes a Vault.
type Option func(*Vault)

// WithMinInterval sets the minimum delay between child processes (default 1s).
func WithMinInterval(d time.Duration) Option { return func(v *Vault) { v.minInterval = d } }

// WithTransferLimit passes --limit-speed to megatools (KiB/s, 0 = unlimited),
// using the binary's own built-in rate limiting.
func WithTransferLimit(kib int) Option { return func(v *Vault) { v.limitSpeed = kib } }

// OpenVault prepares a vault for a public Mega link. It first makes sure the
// newest megatools build is installed for this platform.
func OpenVault(link string, opts ...Option) (*Vault, error) {
	v := &Vault{url: link, minInterval: time.Second}
	for _, o := range opts {
		o(v)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	bin, version, err := ensureMegatools(ctx)
	if err != nil {
		return nil, fmt.Errorf("mega: install megatools: %w", err)
	}
	v.bin, v.version = bin, version
	return v, nil
}

// URL is the link this vault reads.
func (v *Vault) URL() string { return v.url }

// Version is the megatools version in use.
func (v *Vault) Version() string { return v.version }

// Close drops the cached listing. Children are short-lived, so there is no
// process to keep alive; the method exists for API symmetry and future use.
func (v *Vault) Close() error {
	v.cacheMu.Lock()
	v.entries, v.fetched = nil, false
	v.cacheMu.Unlock()
	return nil
}

// systemCABundle finds a CA bundle for megatools' storage-server TLS. The
// static megatools build otherwise looks for a Debian-style path that many
// distributions (e.g. Arch/CachyOS) do not have.
func systemCABundle() string {
	if p := os.Getenv("MEGATOOLS_CA_BUNDLE"); p != "" {
		return p
	}
	for _, p := range []string{
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/ssl/cert.pem",
		"/etc/ssl/certs/ca-bundle.crt",
		"/etc/ca-certificates/extracted/tls-ca-bundle.pem",
		"/etc/pki/tls/certs/ca-bundle.crt",
	} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// childEnv is the environment for megatools children only: the CA bundle is
// scoped to them, never exported to the rest of the app or the system.
func (v *Vault) childEnv() []string {
	env := os.Environ()
	if os.Getenv("MEGATOOLS_CA_BUNDLE") == "" {
		if p := systemCABundle(); p != "" {
			env = append(env, "MEGATOOLS_CA_BUNDLE="+p)
		}
	}
	return env
}

// Scan streams every entry of the vault lazily, in server order (depth-first).
// The first iteration walks the repository through a private megatools child
// and caches the result; later iterations replay the cache without network.
//
// Stop early by breaking out of the loop; the child process is killed.
func (v *Vault) Scan() iter.Seq2[Entry, error] {
	return func(yield func(Entry, error) bool) {
		v.cacheMu.RLock()
		if v.fetched {
			entries := append([]Entry(nil), v.entries...)
			v.cacheMu.RUnlock()
			for _, e := range entries {
				if !yield(e, nil) {
					return
				}
			}
			return
		}
		v.cacheMu.RUnlock()

		v.runMu.Lock()
		defer v.runMu.Unlock()
		if wait := time.Until(v.lastRun.Add(v.minInterval)); wait > 0 {
			time.Sleep(wait)
		}
		v.lastRun = time.Now()

		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		args := []string{"dl", "--no-progress", "--list"}
		if v.limitSpeed > 0 {
			args = append(args, fmt.Sprintf("--limit-speed=%d", v.limitSpeed))
		}
		args = append(args, v.url)
		cmd := exec.CommandContext(ctx, v.bin, args...)
		cmd.Env = v.childEnv()
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			yield(Entry{}, err)
			return
		}
		var errBuf strings.Builder
		cmd.Stderr = &errBuf
		if err := cmd.Start(); err != nil {
			yield(Entry{}, err)
			return
		}
		waited := false
		defer func() { // early stop: kill and reap
			if !waited {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}()

		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		var parser listingParser
		var entries []Entry
		for sc.Scan() {
			e, ok := parser.parse(sc.Text())
			if !ok {
				continue
			}
			entries = append(entries, e)
			if !yield(e, nil) {
				return
			}
		}
		waited = true
		if err := cmd.Wait(); err != nil {
			yield(Entry{}, fmt.Errorf("megatools dl --list: %w: %s", err, strings.TrimSpace(errBuf.String())))
			return
		}
		if err := sc.Err(); err != nil {
			yield(Entry{}, err)
			return
		}
		if parser.root == "" {
			yield(Entry{}, errors.New("megatools output contained no listing"))
			return
		}
		entries = synthesizeParents(entries)
		v.cacheMu.Lock()
		v.entries, v.fetched = entries, true
		v.cacheMu.Unlock()
	}
}

// All reads the whole listing eagerly.
func (v *Vault) All() ([]Entry, error) {
	var out []Entry
	for e, err := range v.Scan() {
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// Refresh drops the cache and reads the repository again.
func (v *Vault) Refresh() ([]Entry, error) {
	v.cacheMu.Lock()
	v.entries, v.fetched = nil, false
	v.cacheMu.Unlock()
	return v.All()
}

// List returns the direct children of path ("" = root).
func (v *Vault) List(path string) ([]Entry, error) {
	entries, err := v.All()
	if err != nil {
		return nil, err
	}
	path = strings.Trim(path, "/")
	var out []Entry
	for _, e := range entries {
		if e.Parent == path {
			out = append(out, e)
		}
	}
	return out, nil
}

// Walk visits every entry below path in listing order. Returning false from fn
// stops the walk.
func (v *Vault) Walk(path string, fn func(Entry) bool) error {
	entries, err := v.All()
	if err != nil {
		return err
	}
	path = strings.Trim(path, "/")
	prefix := ""
	if path != "" {
		prefix = path + "/"
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Path, prefix) {
			continue
		}
		if !fn(e) {
			return nil
		}
	}
	return nil
}

// Filter returns entries whose base name contains substr (case-insensitive).
func (v *Vault) Filter(substr string) ([]Entry, error) {
	entries, err := v.All()
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(substr)
	var out []Entry
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Name), needle) {
			out = append(out, e)
		}
	}
	return out, nil
}

// run is the private child-process driver for one-shot commands: it paces
// commands, spawns megatools with captured output and returns stdout lines.
func (v *Vault) run(args ...string) ([]string, error) {
	v.runMu.Lock()
	defer v.runMu.Unlock()
	if wait := time.Until(v.lastRun.Add(v.minInterval)); wait > 0 {
		time.Sleep(wait)
	}
	v.lastRun = time.Now()

	if v.limitSpeed > 0 && len(args) > 0 {
		args = append([]string{args[0], fmt.Sprintf("--limit-speed=%d", v.limitSpeed)}, args[1:]...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.bin, args...)
	cmd.Env = v.childEnv()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errBuf strings.Builder
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var lines []string
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("megatools %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errBuf.String()))
	}
	return lines, nil
}

// Download fetches one file entry into dstDir and returns the local path.
func (v *Vault) Download(e Entry, dstDir string) (string, error) {
	if e.IsDir {
		return "", fmt.Errorf("mega: %q is a directory", e.Path)
	}
	if e.Link == "" {
		return "", fmt.Errorf("mega: %q has no link", e.Path)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", err
	}
	if _, err := v.run("dl", "--no-progress", "--print-names", "--path="+dstDir, e.Link); err != nil {
		return "", err
	}
	return filepath.Join(dstDir, e.Name), nil
}
