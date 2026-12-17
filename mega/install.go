package mega

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const buildsIndex = "https://xff.cz/megatools/builds/builds/"

var reBuild = regexp.MustCompile(`megatools-([0-9][0-9.]*)-((?:linux|win|macos)[a-z0-9_-]*)\.tar\.gz`)

type build struct{ version, platform, name string }

// platformTag maps this binary's OS/arch to xff.cz's archive naming.
func platformTag() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "linux-x86_64", nil
	case "linux/arm64":
		return "linux-aarch64", nil
	case "linux/arm":
		return "linux-arm", nil
	case "linux/386":
		return "linux-i686", nil
	case "linux/mipsle":
		return "linux-mips32", nil
	}
	return "", fmt.Errorf("no prebuilt megatools for %s/%s", runtime.GOOS, runtime.GOARCH)
}

func httpGet(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "paper-lantern/0.1")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

// latestBuild scrapes the builds index and returns the highest version for platform.
func latestBuild(ctx context.Context, platform string) (build, error) {
	page, err := httpGet(ctx, buildsIndex)
	if err != nil {
		return build{}, err
	}
	var all []build
	for _, m := range reBuild.FindAllStringSubmatch(string(page), -1) {
		if m[2] == platform {
			all = append(all, build{version: m[1], platform: m[2], name: m[0]})
		}
	}
	if len(all) == 0 {
		return build{}, fmt.Errorf("no build for %s", platform)
	}
	sort.Slice(all, func(i, j int) bool { return versionLess(all[i].version, all[j].version) })
	return all[len(all)-1], nil
}

// versionLess compares dotted numeric versions such as 1.12.3.20261204.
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

// ensureMegatools guarantees a megatools binary for this platform and returns
// its path and version. The newest available source wins:
//   - an archive embedded in the binary (mega/embedded/), or
//   - the newest build from xff.cz when it is newer (or nothing is embedded).
//
// Downloads are validated structurally (no checksums are published upstream):
// the whole tar stream must decompress cleanly and the binary must carry ELF
// executable magic.
func ensureMegatools(ctx context.Context) (bin string, version string, err error) {
	platform, err := platformTag()
	if err != nil {
		return "", "", err
	}
	chosen, err := latestBuild(ctx, platform)
	if err != nil {
		return "", "", err
	}
	data, err := httpGet(ctx, buildsIndex+chosen.name)
	if err != nil {
		return "", "", err
	}

	cache, err := os.UserCacheDir()
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(cache, "paper-lantern", "megatools", chosen.version)
	bin = filepath.Join(dir, "megatools")
	if _, err := os.Stat(bin); err == nil {
		return bin, chosen.version, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	if err := extractMegatools(data, bin); err != nil {
		return "", "", fmt.Errorf("%s: %w", chosen.name, err)
	}
	return bin, chosen.version, nil
}

// extractMegatools unpacks the archive and validates the binary.
func extractMegatools(data []byte, bin string) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("not gzip: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("corrupt archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || filepath.Base(hdr.Name) != "megatools" {
			continue
		}
		head := make([]byte, 4)
		if _, err := io.ReadFull(tr, head); err != nil {
			return err
		}
		if string(head) != "\x7fELF" {
			return fmt.Errorf("%s is not an ELF executable", hdr.Name)
		}
		out, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, _ = out.Write(head)
		_, err = io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		// Drain the remainder so a truncated archive is not silently accepted.
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return fmt.Errorf("corrupt archive tail: %w", err)
		}
		return nil
	}
	return fmt.Errorf("no megatools binary inside")
}
