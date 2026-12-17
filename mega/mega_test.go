package mega

import (
	"os"
	"strings"
	"testing"
)

var sampleListing = []string{
	"https://mega.nz/folder/9TU0kRAQ#key Officially Translated Light Novels v25.00/",
	"https://mega.nz/folder/9TU0kRAQ#key/folder/MSlU1IqY Officially Translated Light Novels v25.00/.metadata/",
	"https://mega.nz/folder/9TU0kRAQ#key/file/sfswBIoK Officially Translated Light Novels v25.00/.metadata/BOOKS.tsv",
	"https://mega.nz/folder/9TU0kRAQ#key/folder/Qaky0axB Officially Translated Light Novels v25.00/37C/",
	"https://mega.nz/folder/9TU0kRAQ#key/file/UL90WKAR Officially Translated Light Novels v25.00/37C/37C - Complete [Digital Manga Guild][Scans][C2905911].epub",
	// no folder line for "7th Time Loop": parents must be synthesized
	"https://mega.nz/folder/9TU0kRAQ#key/file/hGFT0TYT Officially Translated Light Novels v25.00/7th Time Loop/7th Time Loop - Vol 01 [Seven Seas][Kobo][62A276D8].epub",
	"https://mega.nz/folder/9TU0kRAQ#key/file/NKNhxbTa Officially Translated Light Novels v25.00/7th Time Loop/7th Time Loop - Vol 02 [Seven Seas][Kobo][45E15270].epub",
}

func TestParseListing(t *testing.T) {
	entries, err := parseListing(sampleListing)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]Entry{}
	for _, e := range entries {
		byPath[e.Path] = e
	}
	if e, ok := byPath["37C"]; !ok || !e.IsDir || e.Parent != "" {
		t.Fatalf("37C folder missing or wrong: %+v (ok=%v)", e, ok)
	}
	if e, ok := byPath["37C/37C - Complete [Digital Manga Guild][Scans][C2905911].epub"]; !ok || e.IsDir || e.Parent != "37C" {
		t.Fatalf("file entry wrong: %+v (ok=%v)", e, ok)
	}
	if e, ok := byPath["7th Time Loop"]; !ok || !e.IsDir {
		t.Fatalf("7th Time Loop folder was not synthesized: %+v (ok=%v)", e, ok)
	}
	if _, ok := byPath[""]; ok {
		t.Fatal("root must not be an entry")
	}
}

func TestParseListingEmpty(t *testing.T) {
	if _, err := parseListing([]string{"", "garbage"}); err == nil {
		t.Fatal("expected error for empty listing")
	}
}

// newTestVault returns a vault with a pre-filled cache (no child process).
func newTestVault(t *testing.T) *Vault {
	t.Helper()
	entries, err := parseListing(sampleListing)
	if err != nil {
		t.Fatal(err)
	}
	return &Vault{url: "https://mega.nz/folder/9TU0kRAQ#key", entries: entries, fetched: true, minInterval: 0}
}

func TestScanFromCache(t *testing.T) {
	v := newTestVault(t)
	var names []string
	for e, err := range v.Scan() {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, e.Name)
	}
	if len(names) != len(v.entries) {
		t.Fatalf("scan yielded %d of %d entries", len(names), len(v.entries))
	}
	// Early break must stop the iteration.
	count := 0
	for range v.Scan() {
		count++
		if count == 2 {
			break
		}
	}
	if count != 2 {
		t.Fatalf("early break did not stop scan: %d", count)
	}
}

func TestChildren(t *testing.T) {
	v := newTestVault(t)
	root, err := v.List("")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range root {
		names = append(names, e.Name)
	}
	// .metadata and 37C come from real folder lines, 7th Time Loop is synthesized.
	if len(names) != 3 || names[0] != ".metadata" || names[1] != "37C" || names[2] != "7th Time Loop" {
		t.Fatalf("unexpected root children: %v", names)
	}
	kids, err := v.List("37C")
	if err != nil || len(kids) != 1 || kids[0].IsDir {
		t.Fatalf("unexpected 37C children: %+v err=%v", kids, err)
	}
}

func TestWalkAndFilter(t *testing.T) {
	v := newTestVault(t)
	var visited []string
	if err := v.Walk("7th Time Loop", func(e Entry) bool {
		visited = append(visited, e.Name)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if len(visited) != 2 {
		t.Fatalf("walk should visit 2 entries, got %v", visited)
	}

	hits, err := v.Filter("vol 01")
	if err != nil || len(hits) != 1 {
		t.Fatalf("filter: %+v err=%v", hits, err)
	}

	count := 0
	_ = v.Walk("", func(e Entry) bool { count++; return count < 2 })
	if count != 2 {
		t.Fatalf("walk did not stop early: %d", count)
	}
}

func TestVersionLess(t *testing.T) {
	if !versionLess("1.11.5.20250706", "1.12.3.20261204") {
		t.Fatal("expected 1.11 < 1.12")
	}
	if versionLess("1.12.3.20261204", "1.12.3.20261204") {
		t.Fatal("equal versions must not be less")
	}
	if !versionLess("1.12.3", "1.12.3.1") {
		t.Fatal("shorter suffix must be less")
	}
}

func TestLiveVault(t *testing.T) {
	link := os.Getenv("MEGA_LIVE_LINK")
	if link == "" {
		t.Skip("set MEGA_LIVE_LINK to exercise the real Mega API")
	}
	v, err := OpenVault(link)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var count int
	for e, err := range v.Scan() {
		if err != nil {
			t.Fatal(err)
		}
		_ = e
		count++
	}
	if count < 100 {
		t.Fatalf("suspiciously small listing: %d entries", count)
	}
	kids, err := v.List("")
	if err != nil || len(kids) == 0 {
		t.Fatalf("root children: %d, err=%v", len(kids), err)
	}
	hits, err := v.Filter("7th time loop")
	if err != nil || len(hits) == 0 {
		t.Fatalf("filter: %d hits, err=%v", len(hits), err)
	}
	if os.Getenv("MEGA_LIVE_DOWNLOAD") != "" {
		all, err := v.All()
		if err != nil {
			t.Fatal(err)
		}
		var target Entry
		for _, e := range all { // smallest metadata file we can find
			if !e.IsDir && strings.HasSuffix(e.Name, ".tsv") {
				target = e
				break
			}
		}
		if target.Path == "" {
			t.Skip("no small file to download")
		}
		dir := t.TempDir()
		local, err := v.Download(target, dir)
		if err != nil {
			t.Fatalf("download %s: %v", target.Path, err)
		}
		if st, err := os.Stat(local); err != nil || st.Size() == 0 {
			t.Fatalf("downloaded file missing or empty: %v", err)
		}
		t.Logf("downloaded %s -> %s", target.Path, local)
	}
	t.Logf("live: %d entries, %d root folders, %d hits for 7th Time Loop (megatools %s)", count, len(kids), len(hits), v.Version())
}
