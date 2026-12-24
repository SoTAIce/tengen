// Package web holds the browser UI, compiled into the binary.
package web

import "embed"

//go:embed index.html icon.png logo.svg app.js dom.js guide.js markdown.js style.css vendor
var Files embed.FS
