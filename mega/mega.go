// Package mega wraps megatools as a controlled child process and exposes a
// small API for reading one public Mega link.
package mega

// Entry is one item in a Mega export: a file or a folder.
type Entry struct {
	Path   string // inside the export, no root prefix
	Name   string
	IsDir  bool
	Link   string // mega.nz link ("" for synthesized parents)
	Parent string // "" = export root
}
