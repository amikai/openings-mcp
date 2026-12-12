package ats

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/successfactors"
)

func TestSuccessFactorsContract(t *testing.T) {
	mock := successfactors.NewMockServer()
	t.Cleanup(mock.Close)
	a := NewSuccessFactorsAdapter(testHTTP)
	a.baseURL = func(string) string { return mock.URL }

	runAdapterContract(t, adapterContract{
		name: "successfactors", adapter: a, buildRegistry: true, rosterCheck: map[string]string{"jobs.sap.com": "SAP"},
		parseURLs: []urlCase{
			{"https://jobs.sap.com/job/1414343333/1414343333/", "jobs.sap.com"},
			{"https://jobs.some-other-tenant.com/search/", ""}, {"https://jobs.lever.co/acme", ""},
		},
		slug: "jobs.sap.com", query: "engineer", queryTotal: 633,
		filterContains: map[string][]string{"country": {"Germany"}, "department": {"Software-Design and Development"}},
		detailID:       "1414343333", detailNoHTML: true, detailContains: []string{"Application Engineering"},
		detail: &JobDetail{
			Title:    "Developer Associate",
			Company:  "SAP",
			Location: "Bangalore, IN, 560066",
			PostedAt: "2026-07-13",
			URL:      "https://jobs.sap.com/job/1414343333/1414343333/",
		},
		detailNotFoundID: "999999999", detailNotFound: "not found", unknownSlug: "not-a-tenant.example.com", unknownSlugErr: "unknown company",
	})

	res := mustSearch(t, a, "jobs.sap.com", SearchParams{Query: "engineer"})
	// The upstream table always returns 25 rows; the adapter trims to the
	// unified page size.
	assert.Len(t, res.Jobs, pageSize)
	assertJobSummary(
		t,
		JobSummary{
			JobID:    "1414343333",
			Title:    "Developer Associate",
			Location: "Bangalore, IN, 560066",
			URL:      "https://jobs.sap.com/job/1414343333/1414343333/",
		},
		res.Jobs[0],
	)
	assert.Equal(t, 0, mustSearch(t, a, "jobs.sap.com", SearchParams{Query: "zzzznonexistentkeyword12345"}).TotalCount)
	assert.NotEmpty(
		t,
		mustSearch(
			t,
			a,
			"jobs.sap.com",
			SearchParams{Query: "engineer", Filters: FilterSet{"country": {"Germany"}, "department": {"Software-Design and Development"}}},
		).Jobs,
	)
	assertSearchErr(t, a, "jobs.sap.com", SearchParams{Filters: FilterSet{"bogus": {"x"}}}, "country")
	assertSearchErr(t, a, "jobs.sap.com", SearchParams{Filters: FilterSet{"country": {"Not A Real Country"}}}, "Germany")

	// Multi-value filter superset (no fanout), combined with single-value filter, and 500 detail error.
	const html = `<html><body><span class="keywordsearch-icon"></span><span class="paginationLabel">Results <b>1 – 3</b> of <b>3</b></span><table><tbody><tr class="data-row"><td class="colTitle"><a class="jobTitle-link" href="/job/x/1000000001/">Berlin Job</a></td><td class="colLocation"><span class="jobLocation">Berlin, DE</span></td></tr><tr class="data-row"><td class="colTitle"><a class="jobTitle-link" href="/job/x/1000000002/">Austin Job</a></td><td class="colLocation"><span class="jobLocation">Austin, US</span></td></tr><tr class="data-row"><td class="colTitle"><a class="jobTitle-link" href="/job/x/1000000003/">Tokyo Job</a></td><td class="colLocation"><span class="jobLocation">Tokyo, JP</span></td></tr></tbody></table></body></html>`
	searchReqs, facetReqs, wantDept := 0, 0, ""
	mux := http.NewServeMux()
	mux.HandleFunc("/services/jobs/options/facetValues/", func(w http.ResponseWriter, _ *http.Request) {
		facetReqs++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"facets":{"map":{"country":[{"translated":"Germany","name":"DE"},{"translated":"United States","name":"US"}],"department":[{"translated":"Engineering","name":"ENG"}]}}}`))
	})
	mux.HandleFunc("/search/", func(w http.ResponseWriter, r *http.Request) {
		searchReqs++
		assert.Empty(t, r.URL.Query().Get("optionsFacetsDD_country"))
		assert.Equal(t, wantDept, r.URL.Query().Get("optionsFacetsDD_department"))
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(html))
	})
	mux.HandleFunc("/job/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a2 := NewSuccessFactorsAdapter(testHTTP)
	a2.baseURL = func(string) string { return srv.URL }

	assert.Equal(t, 3, mustSearch(t, a2, "jobs.sap.com", SearchParams{Filters: FilterSet{"country": {"Germany", "United States"}}}).TotalCount)
	assert.Equal(t, 1, searchReqs)
	assert.Zero(t, facetReqs)

	wantDept = "ENG"
	assert.Equal(
		t,
		3,
		mustSearch(
			t,
			a2,
			"jobs.sap.com",
			SearchParams{Filters: FilterSet{"country": {"Germany", "United States"}, "department": {"Engineering"}}},
		).TotalCount,
	)

	_, err := a2.Detail(t.Context(), "jobs.sap.com", "123")
	require.ErrorContains(t, err, "500")
	assert.NotContains(t, err.Error(), "not found")
}
