package smartrecruiters

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/postings_rsp.json
var mockPostingsRsp []byte

//go:embed testdata/postings_filtered_rsp.json
var mockPostingsFilteredRsp []byte

//go:embed testdata/postings_unknown_company_rsp.json
var mockPostingsUnknownCompanyRsp []byte

//go:embed testdata/posting_detail_rsp.json
var mockPostingDetailRsp []byte

//go:embed testdata/posting_not_found_rsp.json
var mockPostingNotFoundRsp []byte

//go:embed testdata/departments_rsp.json
var mockDepartmentsRsp []byte

// MockUnknownCompany is a companyIdentifier deliberately absent from any
// roster, matching the quirk captured in testdata/postings_unknown_company_rsp.json:
// SmartRecruiters answers HTTP 200 with empty content rather than a 404.
const MockUnknownCompany = "this-company-does-not-exist-xyz"

// NewMockServer returns an httptest.Server serving canned SmartRecruiters
// Posting API fixture responses, so tests never hit the live API. All
// fixtures were captured from Equinox's live board (see testdata/*.hurl).
// The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/v1/companies/equinox/postings": mockhttp.QuerySwitch("q", map[string]http.HandlerFunc{
			"trainer": mockhttp.JSONUTF8(mockPostingsFilteredRsp),
		}, mockhttp.JSONUTF8(mockPostingsRsp)),
		"/v1/companies/" + MockUnknownCompany + "/postings": mockhttp.JSONUTF8(mockPostingsUnknownCompanyRsp),
		"/v1/companies/equinox/postings/744000137225639":    mockhttp.JSONUTF8(mockPostingDetailRsp),
		"/v1/companies/equinox/postings/000000000000":       mockhttp.JSONStatus(http.StatusNotFound, mockPostingNotFoundRsp),
		"/v1/companies/equinox/departments":                 mockhttp.JSONUTF8(mockDepartmentsRsp),
	})
}
