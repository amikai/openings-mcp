package mediatek

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*
var mockFS embed.FS

func readMock(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// NewMockServer returns a fixture-replaying MediaTek careers server. The
// caller owns the server and must close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/trpc/job.getJobs": func(w http.ResponseWriter, r *http.Request) {
			input, err := url.QueryUnescape(r.URL.Query().Get("input"))
			var env struct {
				JSON struct {
					JobQueryInfo struct{ Keywords []string }             `json:"jobQueryInfo"`
					Filters      struct{ Categorys, Locations []string } `json:"filters"`
				} `json:"json"`
			}
			if err != nil || json.Unmarshal([]byte(input), &env) != nil {
				http.Error(w, "bad input", http.StatusBadRequest)
				return
			}
			kw, f := env.JSON.JobQueryInfo.Keywords, env.JSON.Filters
			switch {
			case len(kw) == 1 && kw[0] == "AI":
				mockhttp.WriteJSON(w, http.StatusOK, readMock("jobs_keyword_rsp.json"))
			case len(kw) == 1 && kw[0] == "__mtk_no_such_job_20260720__":
				mockhttp.WriteJSON(w, http.StatusOK, readMock("jobs_empty_rsp.json"))
			case len(f.Categorys) == 1 && f.Categorys[0] == "9020" && len(f.Locations) == 1 && f.Locations[0] == "0000009256":
				mockhttp.WriteJSON(w, http.StatusOK, readMock("jobs_rsp.json"))
			default:
				http.Error(w, "unknown fixture", http.StatusBadRequest)
			}
		},
		"/en/jobs/MTK120220511000": mockhttp.HTML(readMock("job_detail_rsp.html")),
		"/en/jobs/":                mockhttp.HTMLStatus(http.StatusInternalServerError, readMock("job_detail_not_found_rsp.html")),
	})
}
