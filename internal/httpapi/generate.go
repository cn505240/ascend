// Package httpapi serves the REST API defined in api/openapi.yaml.
package httpapi

//go:generate go tool -modfile=../../go.mod oapi-codegen -config oapi.yaml ../../api/openapi.yaml
