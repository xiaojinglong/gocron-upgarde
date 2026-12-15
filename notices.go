// Package notices supplies attribution even when a node is distributed as a single executable.
package notices

import (
	"embed"
	"fmt"
	"io"
	"io/fs"
)

//go:embed LICENSE NOTICE THIRD_PARTY_NOTICES.md docs/licenses/go/README.md docs/licenses/go/texts/*.txt
var files embed.FS

// Write prints only public notices, independent of installation or node credentials.
func Write(w io.Writer) error {
	return fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "===== %s =====\n%s\n", name, body)
		return err
	})
}
