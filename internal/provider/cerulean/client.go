package cerulean

import (
	"errors"
	"fmt"
	"net/http"
)

// IdentifiedClient sends the project User-Agent requested by the public API.
type IdentifiedClient struct {
	Client *http.Client
}

func (c IdentifiedClient) Do(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", "amikai/openings-mcp (+https://github.com/amikai/openings-mcp)")
	return c.Client.Do(req)
}

// OptionalString leaves an unused query parameter out of the request.
func OptionalString(s string) OptString {
	if s == "" {
		return OptString{}
	}
	return NewOptString(s)
}

// APIError exposes the upstream error code and message to tool and CLI callers.
func APIError(err error) error {
	var upstream *ErrorBodyStatusCode
	if errors.As(err, &upstream) {
		return fmt.Errorf("Cerulean returned HTTP %d (%s): %s", upstream.StatusCode, upstream.Response.Error.Code, upstream.Response.Error.Message)
	}
	return err
}
