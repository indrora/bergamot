package server

import (
	"io/fs"

	"github.com/indrora/bergamot/ui"
)

// staticFS returns the --static override or the embedded assets.
func staticFS(dir string) (fs.FS, error) {
	return ui.Static(dir)
}
