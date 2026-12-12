package recruitee

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

const (
	// MockSlug is the live career-site subdomain whose response is captured in
	// testdata/offers_rsp.json.
	MockSlug = "bunq"
	// MockNonRosterSlug is deliberately absent from companies.yaml so ATS tests
	// can exercise a URL-resolved Recruitee tenant outside the curated roster.
	MockNonRosterSlug = "somestartup"
)

//go:embed testdata/offers_rsp.json
var mockOffersRsp []byte

//go:embed testdata/offers_nulls_rsp.json
var mockOffersNullsRsp []byte

// NewMockServer returns a fixture-replaying Recruitee career site. The
// caller owns the server and must close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/offers": mockhttp.JSONUTF8(mockOffersRsp),
		"/":           mockhttp.Status(http.StatusNotFound),
	})
}

// NewNullMockServer returns a fixture-replaying career site whose payload
// contains explicit null fields.
func NewNullMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/offers": mockhttp.JSONUTF8(mockOffersNullsRsp),
	})
}
