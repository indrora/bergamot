// Package ui holds the embedded templates and static assets plus the
// rendering helpers (markup, tripcodes) that are independent of the server.
package ui

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"

	"github.com/gofiber/template/html/v2"
)

//go:embed templates
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Engine returns a template engine. If dir is non-empty it is used instead
// of the embedded templates and reloaded on every request, which is handy
// for theme work.
func Engine(dir string) (*html.Engine, error) {
	var e *html.Engine
	if dir != "" {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("templates dir %q: not a directory", dir)
		}
		e = html.New(dir, ".html")
		e.Reload(true)
	} else {
		sub, err := fs.Sub(templateFS, "templates")
		if err != nil {
			return nil, err
		}
		e = html.NewFileSystem(http.FS(sub), ".html")
	}
	e.AddFunc("fmtSize", FormatSize)
	return e, nil
}

// Static returns the static asset filesystem, embedded or overridden.
func Static(dir string) (http.FileSystem, error) {
	if dir != "" {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("static dir %q: not a directory", dir)
		}
		return http.Dir(dir), nil
	}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	return http.FS(sub), nil
}

// FormatSize renders a byte count for humans.
func FormatSize(n int64) string {
	switch {
	case n < 0:
		return "?"
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
