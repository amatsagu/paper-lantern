// Package mega is the Mega.nz slice of paper-lantern.
//
// It wraps the megatools suite as a controlled child process and exposes a
// small high-level API for one public Mega link:
//
//	w, err := mega.NewMegaWatcher("https://mega.nz/folder/...")
//	defer w.Close()
//
//	entries, err := w.Entries()               // whole repository
//	kids, err := w.Children("7th Time Loop")  // one level
//	w.Walk("", func(e mega.Entry) bool { ...; return true })
//	hits, err := w.Filter("volume 01")        // by name
//
// The watcher makes sure the newest megatools build for this platform is
// installed (downloaded, validated, extracted to the user cache) before it
// runs anything.
package mega

// Entry is one item in a Mega export: a file or a folder.
type Entry struct {
	Path   string // path inside the export, no root prefix, e.g. "86/Side Stories"
	Name   string // base name
	IsDir  bool
	Link   string // mega.nz link of this item ("" for synthesized parents)
	Parent string // parent path ("" = export root)
}
