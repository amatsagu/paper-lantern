package mega

import (
	"errors"
	"path"
	"strings"
)

// listingParser turns "megatools dl --list" lines into entries, one line at a
// time so callers can stream them.
//
// Each line looks like:
//
//	https://mega.nz/folder/<id>#<key> Root Name/
//	https://mega.nz/folder/<id>#<key>/folder/<h> Root Name/Series/
//	https://mega.nz/folder/<id>#<key>/file/<h> Root Name/Series/Series - Vol 01.epub
type listingParser struct {
	root string
	seen map[string]bool
}

// parse consumes one line; ok reports whether it produced an entry.
func (p *listingParser) parse(line string) (Entry, bool) {
	line = strings.TrimSpace(line)
	if line == "" || !strings.HasPrefix(line, "http") {
		return Entry{}, false
	}
	i := strings.IndexByte(line, ' ')
	if i < 0 {
		return Entry{}, false
	}
	link, pth := line[:i], strings.TrimSpace(line[i+1:])
	isDir := strings.HasSuffix(pth, "/")
	pth = strings.TrimSuffix(pth, "/")
	segs := strings.Split(pth, "/")
	if p.root == "" {
		p.root = segs[0] // the export root itself is not an entry
		return Entry{}, false
	}
	if segs[0] != p.root || len(segs) < 2 {
		return Entry{}, false
	}
	if p.seen == nil {
		p.seen = map[string]bool{}
	}
	rel := strings.Join(segs[1:], "/")
	if p.seen[rel] {
		return Entry{}, false
	}
	p.seen[rel] = true
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	return Entry{Path: rel, Name: segs[len(segs)-1], IsDir: isDir, Link: link, Parent: parent}, true
}

// parseListing converts a full listing into entries in one go.
func parseListing(lines []string) ([]Entry, error) {
	var (
		parser listingParser
		out    []Entry
	)
	for _, line := range lines {
		if e, ok := parser.parse(line); ok {
			out = append(out, e)
		}
	}
	if parser.root == "" {
		return nil, errors.New("megatools output contained no listing")
	}
	return synthesizeParents(out), nil
}

// synthesizeParents adds missing intermediate folders so the tree is always
// traversable, even if the server omits a folder line.
func synthesizeParents(entries []Entry) []Entry {
	known := make(map[string]bool, len(entries))
	for _, e := range entries {
		known[e.Path] = true
	}
	var extra []Entry
	for _, e := range entries {
		for p := e.Parent; p != "" && p != "."; p = path.Dir(p) {
			if known[p] {
				continue
			}
			known[p] = true
			parent := path.Dir(p)
			if parent == "." {
				parent = ""
			}
			extra = append(extra, Entry{Path: p, Name: path.Base(p), IsDir: true, Parent: parent})
		}
	}
	return append(entries, extra...)
}
