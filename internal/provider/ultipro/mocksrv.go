package ultipro

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*
var mockFS embed.FS

func readMock(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// MockCompanyCode/MockBoardID/MockOpportunityID/MockNotFoundOpportunityID
// identify the fixtures captured from TechnoServe's live board (see
// testdata/*.hurl). MockUnknownCompanyCode is deliberately absent from any
// roster, matching testdata/search_unknown_company_req.hurl's 404.
const (
	MockCompanyCode           = "TEC1006TESER"
	MockBoardID               = "18180d88-ced0-4361-bd09-d5eef66dab24"
	MockOpportunityID         = "0b81b2f5-ffe3-4604-93b8-19d912c2424f"
	MockNotFoundOpportunityID = "00000000-0000-0000-0000-000000000000"
	MockUnknownCompanyCode    = "NOSUCHCOMPANYXYZ"
)

// MockFilteredCategoryID is the Finance category id used in the
// filtered-search fixture (testdata/search_filtered_rsp.json).
const MockFilteredCategoryID = "d3bcb1ec-cbcc-4681-8111-cbd37e2f7ae6"

// NewMockServer returns an httptest.Server serving canned UltiPro fixture
// responses for MockCompanyCode/MockBoardID, so tests never hit the live
// API. The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	prefix := "/" + MockCompanyCode + "/JobBoard/" + MockBoardID
	return mockhttp.Server(map[string]http.HandlerFunc{
		prefix + "/JobBoardView/LoadSearchResults": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				OpportunitySearch struct {
					Filters []struct {
						FieldName int      `json:"fieldName"`
						Values    []string `json:"values"`
					} `json:"Filters"`
				} `json:"opportunitySearch"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, f := range body.OpportunitySearch.Filters {
				if f.FieldName == 5 && len(f.Values) > 0 && f.Values[0] == MockFilteredCategoryID {
					mockhttp.WriteJSONUTF8(w, http.StatusOK, readMock("search_filtered_rsp.json"))
					return
				}
			}
			mockhttp.WriteJSONUTF8(w, http.StatusOK, readMock("search_rsp.json"))
		},
		"/" + MockUnknownCompanyCode + "/JobBoard/" + MockBoardID + "/JobBoardView/LoadSearchResults": mockhttp.Status(http.StatusNotFound),
		prefix + "/JobBoardView/GetFilters":                    mockhttp.JSONUTF8(readMock("filters_rsp.json")),
		prefix + "/JobBoardViewMore/ViewMorePhysicalLocations": mockhttp.JSONUTF8(readMock("view_more_locations_rsp.json")),
		prefix + "/JobBoardViewMore/ViewMoreJobCategories":     mockhttp.JSONUTF8(readMock("view_more_categories_rsp.json")),
		prefix + "/OpportunityDetail": mockhttp.QuerySwitch("opportunityId", map[string]http.HandlerFunc{
			MockOpportunityID: mockhttp.HTML(readMock("detail_rsp.html")),
		}, mockhttp.HTML(readMock("detail_not_found_rsp.html"))),
	})
}
