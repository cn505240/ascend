// Package api embeds the OpenAPI document, which is the API's contract and published docs.
package api

import _ "embed"

// Spec is api/openapi.yaml.
//
//go:embed openapi.yaml
var Spec []byte
