package oracle

import (
	"bytes"
	"embed"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*
var mockFS embed.FS

func readMock(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// NewMockServer returns an httptest.Server that mimics the Oracle Recruiting
// Cloud Candidate Experience API with captured public response fixtures. The
// caller owns the server and must close it.
func NewMockServer() *httptest.Server {
	var server *httptest.Server
	server = mockhttp.Server(map[string]http.HandlerFunc{
		"/hcmUI/CandidateExperience/en/sites/Mayo-US/jobs": func(w http.ResponseWriter, r *http.Request) {
			page := bytes.ReplaceAll(readMock("careers_page_rsp.html"), []byte("https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com:443"), []byte(server.URL))
			mockhttp.WriteHTML(w, http.StatusOK, page)
		},
		"/hcmRestApi/resources/latest/recruitingCEJobRequisitions": func(w http.ResponseWriter, r *http.Request) {
			finder := r.URL.Query().Get("finder")
			file := "search_rsp.json"
			switch {
			case strings.Contains(finder, `keyword="analyst"`):
				file = "search_filtered_rsp.json"
			case strings.Contains(finder, "facetsList=TITLES;LOCATIONS;CATEGORIES;WORKPLACE_TYPES;POSTING_DATES;WORK_LOCATIONS;ORGANIZATIONS"):
				file = "search_facets_rsp.json"
			}
			mockhttp.WriteJSON(w, http.StatusOK, readMock(file))
		},
		"/hcmRestApi/resources/latest/recruitingCEJobRequisitionDetails": func(w http.ResponseWriter, r *http.Request) {
			file := "job_detail_rsp.json"
			if strings.Contains(r.URL.Query().Get("finder"), `Id="999999999999"`) {
				file = "job_detail_not_found_rsp.json"
			}
			mockhttp.WriteJSON(w, http.StatusOK, readMock(file))
		},
	})
	return server
}
