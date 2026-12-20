package api

import (
	"html/template"
	"strings"
)

// The transcript is text in the template. Even a Markdown image or link
// supplied in a message cannot introduce an active element or a request.
var chatHTML = template.Must(template.New("chat").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>{{.Title}}</title>
<style>
:root { color-scheme: light dark; }
body { font: 1rem/1.6 system-ui, sans-serif; max-width: 46rem; margin: 2rem auto; padding: 0 1rem; overflow-wrap: anywhere; }
h1, h2 { line-height: 1.25; }
h2 { font-size: 1rem; }
section { margin-block: 1.5rem; }
.message { white-space: pre-wrap; }
</style>
</head>
<body>
<main>
<header><h1>{{.Title}}</h1><p>{{.Date}} · {{.Bot}}</p></header>
{{range .Sections}}<section>
{{if .Heading}}<h2>{{.Heading}}</h2>{{end}}
<div class="message">{{.Body}}</div>
</section>
{{end}}</main>
</body>
</html>
`))

func (chat exportChat) html() (string, error) {
	var b strings.Builder
	err := chatHTML.Execute(&b, chat)
	return b.String(), err
}
