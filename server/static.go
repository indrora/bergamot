package server

import (
	"net/http"

	"github.com/indrora/bergamot/ui"
)

func staticFS(dir string) (http.FileSystem, error) {
	return ui.Static(dir)
}
