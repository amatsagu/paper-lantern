// Command megademo downloads the newest megatools build for this platform,
// validates it and drives it as a controlled child process.
//
//	go run ./cmd/megademo -link "https://mega.nz/folder/..."
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const index = "https://xff.cz/megatools/builds/builds/"

var reBuild = regexp.MustCompile(`megatools-([0-9][0-9.]*)-((?:linux|win|macos)[a-z0-9_-]*)\.tar\.gz`)

type build struct{ version, platform, name string }

func platformTag() (string, bool) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "linux-x86_64", true
	case "linux/arm64":
		return "linux-aarch64", true
	case "linux/arm":
		return "linux-arm", true
	case "linux/386":
		return "linux-i686", true
	case "linux/mipsle":
		return "linux-mips32", true
	}
	return "", false // windows builds are .zip; this demo handles tar.gz only
}

func get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// latest scrapes the builds index and returns the highest version matching platform.
func latest(ctx context.Context, platform string) (build, error) {
	page, err := get(ctx, index)
	if err != nil {
		return build{}, err
	}
	var all []build
	for _, m := range reBuild.FindAllStringSubmatch(string(page), -1) {
		if m[2] == platform {
			all = append(all, build{m[1], m[2], m[0]})
		}
	}
	if len(all) == 0 {
		return build{}, fmt.Errorf("no build for %s", platform)
	}
	sort.Slice(all, func(i, j int) bool { return versionLess(all[i].version, all[j].version) })
	return all[len(all)-1], nil
}

func versionLess(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, _ := strconv.Atoi(as[i])
		y, _ := strconv.Atoi(bs[i])
		if x != y {
			return x < y
		}
	}
	return len(as) < len(bs)
}

// install downloads and validates the archive, extracting the binary.
// No checksums are published, so validation is structural: the whole tar
// stream must decompress cleanly and the binary must be an ELF executable.
func install(ctx context.Context, b build) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "paper-lantern", "megatools", b.version)
	bin := filepath.Join(dir, "megatools")
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	data, err := get(ctx, index+b.name)
	if err != nil {
		return "", err
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("not gzip: %w", err)
	}
	tr := tar.NewReader(gz)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("corrupt archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || filepath.Base(hdr.Name) != "megatools" {
			continue
		}
		head := make([]byte, 4)
		if _, err := io.ReadFull(tr, head); err != nil {
			return "", err
		}
		if string(head) != "\x7fELF" {
			return "", fmt.Errorf("%s is not an ELF executable", hdr.Name)
		}
		out, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return "", err
		}
		_, _ = out.Write(head)
		_, err = io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(io.Discard, tr); err != nil { // verify the rest of the stream
			return "", fmt.Errorf("corrupt archive tail: %w", err)
		}
		return bin, nil
	}
	return "", fmt.Errorf("no megatools binary in %s", b.name)
}

// run spawns the child with piped stdio, optionally writes to its stdin,
// and streams stdout/stderr line by line.
func run(ctx context.Context, input, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if input != "" {
		io.WriteString(stdin, input)
	}
	stdin.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			fmt.Println(sc.Text())
		}
	}()
	sc := bufio.NewScanner(stderr)
	for sc.Scan() {
		fmt.Fprintln(os.Stderr, sc.Text())
	}
	<-done
	return cmd.Wait()
}

func main() {
	link := flag.String("link", "", "mega link to list with 'megatools dl --list'")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	tag, ok := platformTag()
	if !ok {
		fmt.Fprintf(os.Stderr, "megademo: no build for %s/%s\n", runtime.GOOS, runtime.GOARCH)
		os.Exit(1)
	}
	b, err := latest(ctx, tag)
	if err == nil {
		var bin string
		if bin, err = install(ctx, b); err == nil {
			fmt.Printf("megatools %s ready at %s\n", b.version, bin)
			args := []string{"--help"}
			if *link != "" {
				args = []string{"dl", "--list", *link}
			}
			err = run(ctx, "", bin, args...)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "megademo:", err)
		os.Exit(1)
	}
}
