// Package api embeds the OpenAPI 3.1 wire contract for cmux-manager-web.
//
// The source of truth is docs/api.md; the committed transcription lives in
// openapi.yaml next to this file. internal/api imports the bytes as
// api.OpenAPIYAML and serves/parses them, and the SPA client generator
// (CI gate openapi-check) reads the same document.
package api

import _ "embed"

// OpenAPIYAML is the full OpenAPI 3.1 document, embedded verbatim from
// openapi.yaml. internal/api must not regenerate it at runtime; treat the
// bytes as read-only.
//
//go:embed openapi.yaml
var OpenAPIYAML []byte
