package cake

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	ctx := t.Context()
	srv := mockhttp.Server(map[string]http.HandlerFunc{
		"/api/client/v1/jobs/search": func(w http.ResponseWriter, r *http.Request) {
			// Same minimal request as testdata/jobs_req.hurl, which captured
			// jobs_rsp.json.
			assert.Equal(t, []string{http.MethodPost, "application/json"}, []string{r.Method, r.Header.Get("Content-Type")})
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			assert.JSONEq(t, `{"query":"Golang","sort_by":"popularity","filters":{}}`, string(body))
			mockhttp.WriteJSON(w, http.StatusOK, fixture("jobs_rsp.json"))
		},
		"/api/client/v1/jobs/senior-golang-web-backend-engineer-taoyuan": func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			mockhttp.WriteJSON(w, http.StatusOK, fixture("job_detail_rsp.json"))
		},
	})
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)

	got, err := c.SearchJobs(ctx, &JobSearchRequest{
		Query:   "Golang",
		SortBy:  JobSearchRequestSortByPopularity,
		Filters: JobSearchFilters{},
	})
	require.NoError(t, err)
	var wantSearch struct {
		TotalEntries int `json:"total_entries"`
		TotalPages   int `json:"total_pages"`
		PerPage      int `json:"per_page"`
		CurrentPage  int `json:"current_page"`
		Data         []struct {
			Path        string `json:"path"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Page        struct {
				Path string `json:"path"`
			} `json:"page"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(fixture("jobs_rsp.json"), &wantSearch))
	assert.Equal(t, []any{
		NewNilInt(wantSearch.TotalEntries),
		NewNilInt(wantSearch.TotalPages),
		NewNilInt(wantSearch.PerPage),
		NewNilInt(wantSearch.CurrentPage),
		wantSearch.Data[0].Page.Path,
	},
		[]any{
			got.TotalEntries,
			got.TotalPages,
			got.PerPage,
			got.CurrentPage,
			got.Data[0].Page.Value.Path.Value,
		})
	require.Len(t, got.Data, len(wantSearch.Data))
	for i, w := range wantSearch.Data {
		assert.Equal(t, []any{
			w.Path,
			NewNilString(w.Title),
			NewNilString(w.Description),
		}, []any{
			got.Data[i].Path,
			got.Data[i].Title,
			got.Data[i].Description,
		})
	}

	det, err := c.GetJobDetail(ctx, GetJobDetailParams{Path: "senior-golang-web-backend-engineer-taoyuan"})
	require.NoError(t, err)
	var wantDet struct {
		ID           int    `json:"id"`
		Path         string `json:"path"`
		PagePath     string `json:"page_path"`
		Title        string `json:"title"`
		Description  string `json:"description"`
		Requirements string `json:"requirements"`
	}
	require.NoError(t, json.Unmarshal(fixture("job_detail_rsp.json"), &wantDet))
	assert.Equal(t, []any{
		NewNilInt(wantDet.ID),
		NewNilString(wantDet.Path),
		NewNilString(wantDet.PagePath),
		NewNilString(wantDet.Title),
		NewNilString(wantDet.Description),
		NewNilString(wantDet.Requirements),
	},
		[]any{
			det.ID,
			det.Path,
			det.PagePath,
			det.Title,
			det.Description,
			det.Requirements,
		})
}
