// Package worker embeds the Cloudflare Worker so that the desktop app can deploy
// it and the self-hosted server can serve the same web page.
package worker

import _ "embed"

//go:embed src/index.js
var Script []byte

//go:embed src/index.html
var Page []byte

// CompatibilityDate must match wrangler.toml.
const CompatibilityDate = "2026-01-01"
