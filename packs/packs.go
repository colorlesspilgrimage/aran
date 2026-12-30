// Package packs embeds the jurisdiction packs shipped with the aran binary so
// that a deployed binary can render legal documents and load pack rules
// without a packs/ directory next to the working directory.
package packs

import (
	"embed"
	"io/fs"
)

//go:embed us
var embedded embed.FS

// FS is the embedded pack tree rooted at the packs directory, e.g.
// "us/pack.yaml" or "us/templates/demand_letter.md".
var FS, _ = fs.Sub(embedded, ".")

// Read returns the bytes of a file inside a bundled pack. id is the pack
// directory name (e.g. "us") and rel is a slash-separated path relative to
// that pack (e.g. "pack.yaml").
func Read(id, rel string) ([]byte, error) {
	if id == "" || rel == "" {
		return nil, fs.ErrNotExist
	}
	return fs.ReadFile(FS, id+"/"+rel)
}
