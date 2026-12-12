package amazon

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*
var testdataFS embed.FS

func td(name string) []byte {
	b, _ := testdataFS.ReadFile("testdata/" + name)
	return b
}

// NewMockServer returns an httptest.Server that replays captured Amazon Jobs
// API responses. The caller owns the server and must close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/en/search.json": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			file := "jobs_rsp.json"
			switch q.Get("base_query") {
			case "3164253":
				file = "job_detail_rsp.json"
			case "9999999999":
				file = "job_detail_notfound_rsp.json"
			case "soft-error":
				file = "jobs_soft_error_rsp.json"
			default:
				if len(q["normalized_country_code[]"]) > 0 {
					file = "jobs_filtered_rsp.json"
				}
			}
			mockhttp.WriteJSONUTF8(w, http.StatusOK, td(file))
		},
	})
}
