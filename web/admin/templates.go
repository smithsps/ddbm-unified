// Package admin provides the embedded server-rendered templates for the Go
// administration surface. Keeping them embedded makes the executable a single
// deployable artifact.
package admin

import (
	"embed"
	"html/template"
)

//go:embed templates/*.html
var files embed.FS

// Login, Dashboard, and Markets return independent page template sets. The
// content block is deliberately parsed only with its matching page.
func Login() (*template.Template, error) { return template.ParseFS(files, "templates/login.html") }

func Dashboard() (*template.Template, error) {
	return template.ParseFS(files, "templates/layout.html", "templates/dashboard.html")
}

func Markets() (*template.Template, error) {
	return template.ParseFS(files, "templates/layout.html", "templates/markets.html")
}

func Roles() (*template.Template, error) {
	return template.ParseFS(files, "templates/layout.html", "templates/roles.html")
}

func Riot() (*template.Template, error) {
	return template.ParseFS(files, "templates/layout.html", "templates/riot.html")
}
