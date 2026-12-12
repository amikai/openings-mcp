//go:generate go tool github.com/ogen-go/ogen/cmd/ogen --config ../ogen.yaml --target . -package jobicy --clean openapi.yaml

// Package jobicy provides a client for the official Jobicy remote-jobs
// feed API. The API's shape and quirks are documented in openapi.yaml.
package jobicy
