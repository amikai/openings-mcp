// Package eightfold provides an Eightfold career-site client and curated tenant roster.
package eightfold

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const (
	// MockDomain is the tenant domain every fixture was captured against (see
	// testdata/*.hurl). NewMockServer only answers this domain.
	MockDomain = "morganstanley.com"
	// MockPositionID is the position_id embedded in search_rsp.json's first
	// result and position_details_rsp.json, so a test can chain a search result
	// straight into a detail fetch.
	MockPositionID = 549798858854
)

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata/*.json
var mockFS embed.FS

func fixture(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// RosterCompany is a confirmed organization hosting a public Eightfold
// career site, drawn from a curated list
// (internal/provider/eightfold/companies.yaml). Every entry was verified
// live against the PCSX search API (HTTP 200 with a nonzero position
// count). Tenant and Domain are the two values every PCSX request needs:
// Tenant picks the <tenant>.eightfold.ai host, and Domain must match the
// tenant's registered company domain exactly, or the server answers with
// its HTML shell instead of JSON.
type RosterCompany struct {
	Name   string `yaml:"company" json:"company"`
	Tenant string `yaml:"tenant" json:"tenant"`
	Domain string `yaml:"domain" json:"domain"`
}

func (c RosterCompany) CareersURL() string { return "https://" + c.Tenant + ".eightfold.ai/careers" }

var (
	Companies = roster.MustLoad("eightfold", companiesYAML, func(c RosterCompany) string { return c.Name })
	// CompaniesByTenant looks up a confirmed company by tenant slug. Keys are
	// lowercased, so callers must lowercase their input before indexing.
	CompaniesByTenant = roster.Index(Companies, func(c RosterCompany) string { return c.Tenant })
)

// BrowserTransport sets the headers Eightfold's edge requires to see on
// every request. Go's default User-Agent ("Go-http-client/1.1") gets a
// bare HTTP 403 instead of JSON; a browser-shaped one is accepted. Wrap it
// around an *http.Client and pass that to NewClient via WithClient.
type BrowserTransport struct{ Base http.RoundTripper }

func (t BrowserTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", httpx.BrowserUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	return cmp.Or(t.Base, http.DefaultTransport).RoundTrip(req)
}

// MergedFacets concatenates FilterDef.SmartFilters and FilterDef.AllFilters
// into one facet list, so every caller (the unified adapter in internal/ats
// and the debug CLI in cmd/eightfold) discovers the same facets the same
// way. AllFilters is a second, usually-disjoint facet list some tenants
// (observed: Eaton, Infineon, Qualcomm) populate instead of smartFilters,
// normalized here to the SmartFilter shape.
//
// An allFilters option whose label isn't a JSON string is dropped.
// Live-verified on 2026-07-14: Eaton's and Qualcomm's "latlong" facets
// (latlong_non_remote) send an integer nearby-postings count as label instead
// of a name, which is not a pickable filter value, and AllFilterOption leaves
// label untyped specifically so decoding the rest of the response doesn't fail
// because of it. A facet whose options were all dropped this way (or whose
// options were null to begin with) is omitted.
func MergedFacets(fd FilterDef) []SmartFilter {
	facets := append(make([]SmartFilter, 0, len(fd.SmartFilters)+len(fd.AllFilters)), fd.SmartFilters...)
	for _, af := range fd.AllFilters {
		var opts []SmartFilterOption
		for _, o := range af.Options {
			if label := ""; json.Unmarshal(o.Label, &label) == nil {
				opts = append(opts, SmartFilterOption{Label: label, Value: o.Value})
			}
		}
		if len(opts) > 0 {
			facets = append(facets, SmartFilter{
				FilterName: af.FilterName,
				Title:      af.Title,
				Options:    opts,
			})
		}
	}
	return facets
}

// FilteredSearch is the input to SearchFiltered: transport, tenant base URL,
// typed search params, and resolved facet filter values.
type FilteredSearch struct {
	HTTPClient *http.Client
	BaseURL    string
	Params     SearchParams
	Filters    map[string][]string
}

// SearchFiltered issues a search request with server-side facet filters
// applied, bypassing the generated Client. Facet filters are sent as
// filter_<facetName>=<value> query parameters (repeatable per value for OR
// semantics), and facetName is tenant-specific: discovered at runtime
// from an unfiltered search response's data.filterDef.smartFilters, never
// known ahead of time. OpenAPI has no way to declare a dynamically-named
// parameter, so this builds the request by hand and decodes into the same
// generated SearchResponse type the typed client uses.
func SearchFiltered(ctx context.Context, r FilteredSearch) (*SearchResponse, error) {
	u, err := url.Parse(r.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("eightfold: parse base URL %q: %w", r.BaseURL, err)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/pcsx/search"
	q := url.Values{
		"domain":   {r.Params.Domain},
		"query":    {r.Params.Query.Or("")},
		"location": {r.Params.Location.Or("")},
		"start":    {strconv.Itoa(r.Params.Start.Or(0))},
	}
	for name, values := range r.Filters {
		q["filter_"+name] = append(q["filter_"+name], values...)
	}
	u.RawQuery = q.Encode()
	// A domain that doesn't match the tenant's registered value gets the site's
	// HTML shell back, not JSON, surfaced here as a decode error rather than
	// silently returned as an empty result.
	out, err := httpx.GetJSON[SearchResponse](ctx, r.HTTPClient, u.String(), map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, fmt.Errorf("eightfold: search: %w", err)
	}
	return &out, nil
}

// NewMockServer returns an httptest.Server serving canned Eightfold PCSX
// fixture responses, so tests never hit the live API. All fixtures were
// captured from morganstanley.eightfold.ai (see testdata/*.hurl). The
// caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/pcsx/search": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			f := "search_rsp.json"
			if q.Get("filter_businessarea") == "technology" {
				f = "search_filter_rsp.json"
			} else if q.Get("query") == "engineer" && q.Get("location") == "New York" {
				f = "search_query_rsp.json"
			}
			mockhttp.WriteJSON(w, http.StatusOK, fixture(f))
		},
		"/api/pcsx/position_details": mockhttp.QuerySwitch(
			"position_id",
			map[string]http.HandlerFunc{
				"1": mockhttp.JSONStatus(http.StatusNotFound, fixture("position_details_not_found_rsp.json")),
			},
			mockhttp.JSON(fixture("position_details_rsp.json")),
		),
	})
}
