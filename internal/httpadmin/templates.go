package httpadmin

import (
	"embed"
	"html/template"
)

//go:embed templates/*.html
var templateFiles embed.FS

// Each page gets an independent template set because every content block uses
// the same name and must only be parsed with its matching layout.
func loginTemplate() (*template.Template, error) {
	return template.ParseFS(templateFiles, "templates/login.html")
}

func dashboardTemplate() (*template.Template, error) {
	return template.ParseFS(templateFiles, "templates/layout.html", "templates/dashboard.html")
}

func marketsTemplate() (*template.Template, error) {
	return template.ParseFS(templateFiles, "templates/layout.html", "templates/markets.html")
}

func rolesTemplate() (*template.Template, error) {
	return template.ParseFS(templateFiles, "templates/layout.html", "templates/roles.html")
}

func riotTemplate() (*template.Template, error) {
	return template.ParseFS(templateFiles, "templates/layout.html", "templates/riot.html")
}
