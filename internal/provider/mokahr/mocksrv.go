package mokahr

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

// Identifiers the fixtures were captured against, so tests and the ATS
// adapter address the mock server without repeating literals.
const (
	MockOrgID        = "high-flyer"
	MockSiteID       = "140576"
	MockJobID        = "7dcd6fde-84f1-4deb-890c-f1f275df0efc"
	MockUnknownOrgID = "openings-mcp-no-such-org"
	MockUnknownJobID = "00000000-0000-0000-0000-000000000000"
	// MockNoLocationOrgID / MockNoLocationSiteID address a second captured
	// tenant, one of those whose listing carries "locations": null and whose
	// aggregations come back empty.
	MockNoLocationOrgID  = "vanke"
	MockNoLocationSiteID = "36266"
	// MockZeroTotalSiteID serves a capture taken without needStat, where the
	// board reports total 0 alongside a full page of jobs. Nothing upstream
	// addresses that shape by site id; the id is the mock's way of reaching a
	// real response a caller cannot otherwise ask for.
	MockZeroTotalSiteID = "140576-zero-total"
	// MockFilteredLocationID narrows the captured board to two postings, so a
	// request that drops LocationIds returns a visibly different set.
	MockFilteredLocationID = 655446
	// MockKeyword matches exactly one posting's title upstream.
	MockKeyword = "运维"
	// MockPageSize is how many jobs each captured page holds. The mock hands
	// out two such pages and then the captured past-the-end page, so a caller
	// reading the whole board makes three requests for 10 distinct jobs — the
	// real board's total, 35, is what every page reports.
	MockPageSize = 5
	// MockTotal is the board size the captured fixtures report.
	MockTotal = 35
)

//go:embed testdata/*.json
var mockFS embed.FS

func writeMock(w http.ResponseWriter, file string) {
	b, _ := mockFS.ReadFile("testdata/" + file)
	mockhttp.WriteJSONUTF8(w, http.StatusOK, b)
}

// mockRequest is the union of the request fields the mock routes on.
type mockRequest struct {
	OrgID       string `json:"orgId"`
	SiteID      string `json:"siteId"`
	JobID       string `json:"jobId"`
	Keyword     string `json:"keyword"`
	Offset      int    `json:"offset"`
	LocationIDs []int  `json:"locationIds"`
	ZhinengIDs  []int  `json:"zhinengIds"`
}

// NewMockServer returns an httptest.Server replaying the captured MokaHR
// fixtures, so tests never hit the live API. The fixtures are stored exactly
// as MokaHR sent them — still obfuscated — so a client talking to this server
// exercises the real deobfuscation path.
//
// Every endpoint is a POST to a fixed path, so requests are routed on their
// body rather than on the URL.
func NewMockServer() *httptest.Server {
	decode := func(r *http.Request) (req mockRequest) {
		_ = json.NewDecoder(r.Body).Decode(&req)
		return req
	}
	return mockhttp.Server(map[string]http.HandlerFunc{
		"POST /api/outer/ats-apply/website/jobs/v2": func(w http.ResponseWriter, r *http.Request) {
			req := decode(r)
			switch {
			case req.OrgID == MockNoLocationOrgID && req.SiteID == MockNoLocationSiteID:
				writeMock(w, "jobs_no_locations_rsp.json")
			case req.OrgID == MockOrgID && req.SiteID == MockZeroTotalSiteID && req.Offset == 0:
				writeMock(w, "jobs_zero_total_rsp.json")
			// Later offsets reuse the ordinary captures, so a caller that
			// keeps reading past the useless total finds a real second page.
			case req.OrgID == MockOrgID && req.SiteID == MockZeroTotalSiteID && req.Offset >= 2*MockPageSize:
				writeMock(w, "jobs_end_rsp.json")
			case req.OrgID == MockOrgID && req.SiteID == MockZeroTotalSiteID:
				writeMock(w, "jobs_page2_rsp.json")
			case req.OrgID != MockOrgID || req.SiteID != MockSiteID:
				writeMock(w, "jobs_unknown_site_rsp.json")
			case len(req.LocationIDs) > 0 || len(req.ZhinengIDs) > 0:
				writeMock(w, "jobs_filtered_rsp.json")
			case req.Keyword != "":
				writeMock(w, "jobs_keyword_rsp.json")
			case req.Offset >= 2*MockPageSize:
				writeMock(w, "jobs_end_rsp.json")
			case req.Offset >= MockPageSize:
				writeMock(w, "jobs_page2_rsp.json")
			default:
				writeMock(w, "jobs_rsp.json")
			}
		},
		"POST /api/outer/ats-apply/website/job": func(w http.ResponseWriter, r *http.Request) {
			req := decode(r)
			if req.OrgID != MockOrgID || req.SiteID != MockSiteID || req.JobID != MockJobID {
				writeMock(w, "job_not_found_rsp.json")
				return
			}
			writeMock(w, "job_rsp.json")
		},
		"POST /api/outer/ats-apply/website/jobs/v2/filterFieldsAggregations": func(w http.ResponseWriter, r *http.Request) {
			req := decode(r)
			switch {
			case req.OrgID == MockNoLocationOrgID && req.SiteID == MockNoLocationSiteID:
				writeMock(w, "filter_aggregations_empty_rsp.json")
			case req.OrgID != MockOrgID || req.SiteID != MockSiteID:
				writeMock(w, "jobs_unknown_site_rsp.json")
			default:
				writeMock(w, "filter_aggregations_rsp.json")
			}
		},
	})
}
