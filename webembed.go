package boxes

import (
	"embed"
	"io/fs"
)

//go:embed all:web/build
var embeddedWebFS embed.FS

// WebFS returns the compiled SvelteKit 5 static PWA filesystem rooted at web/build.
func WebFS() (fs.FS, error) {
	return fs.Sub(embeddedWebFS, "web/build")
}
