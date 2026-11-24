package views

import (
	"embed"
	"net/http"
	"os"

	"github.com/gofiber/template/pug/v3"
)

// Embed a directory
//
//go:embed *.pug
var embedViewsDir embed.FS

func Initialize() *pug.Engine {

	/* Views with PUG */

	var engine *pug.Engine

	if os.Getenv("RUN_ENV") == "DEV" {
		engine = pug.NewFileSystem(http.Dir("./pkg/views"), ".pug")
		engine.Reload(true)
	} else {
		engine = pug.NewFileSystem(http.FS(embedViewsDir), ".pug")
	}

	return engine
}
