package ats

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/ultipro"
)

// mockUltiProSlug is a roster-shaped slug (lowercase company code) whose
// resolved Company happens to match the mock fixtures' company code and
// board id, so testUltiProAdapter's baseURL override always applies
// regardless of which company the slug names.
const mockUltiProSlug = "tec1006teser"

func testUltiProAdapter(t *testing.T) *UltiProAdapter {
	t.Helper()
	mock := ultipro.NewMockServer()
	t.Cleanup(mock.Close)
	a := NewUltiProAdapter(testHTTP)
	a.baseURL = func(s ultipro.CareersSite) string { return mock.URL + "/" + s.CompanyCode + "/JobBoard/" + s.BoardID }
	return a
}

func TestUltiProContract(t *testing.T) {
	a := testUltiProAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "ultipro", adapter: a, buildRegistry: true, rosterCheck: map[string]string{mockUltiProSlug: "TechnoServe"},
		parseURLs: []urlCase{
			{"https://recruiting.ultipro.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24/", mockUltiProSlug},
			// Same code and board id, but the curated host is recruiting2 —
			// must not collapse onto a roster entry with a different host.
			{"https://recruiting2.ultipro.com/SAL1002/JobBoard/bcc2e2d1-d94c-2041-4126-28086417eb0a/", "sal1002"},
			{
				"https://recruiting.ultipro.com/UNKNOWNCODE/JobBoard/00000000-0000-0000-0000-000000000000/",
				"https://recruiting.ultipro.com/UNKNOWNCODE/JobBoard/00000000-0000-0000-0000-000000000000/",
			},
			{
				"https://recruiting.ultipro.com/TEC1006TESER/JobBoard/00000000-0000-0000-0000-000000000000/",
				"https://recruiting.ultipro.com/TEC1006TESER/JobBoard/00000000-0000-0000-0000-000000000000/",
			},
			{
				"https://recruiting.ultipro.com/SAL1002/JobBoard/bcc2e2d1-d94c-2041-4126-28086417eb0a/",
				"https://recruiting.ultipro.com/SAL1002/JobBoard/bcc2e2d1-d94c-2041-4126-28086417eb0a/",
			},
			{"https://boards.greenhouse.io/x", ""},
		},
		slug: mockUltiProSlug, searchTotal: 90, searchJobsLen: 20, searchCheckAll: true, searchCheckDate: true,
		filterContains: map[string][]string{"department": {"Finance"}},
		detailID:       ultipro.MockOpportunityID, detail: &JobDetail{
			JobID:   ultipro.MockOpportunityID,
			Title:   "Conseiller Senior en Partenariat-BeniBiz",
			Company: "TechnoServe",
		},
		detailNotFoundID: ultipro.MockNotFoundOpportunityID, detailNotFound: "not found",
	})

	first := mustSearch(t, a, mockUltiProSlug, SearchParams{}).Jobs[0]
	assert.Len(t, first.PostedAt, 10)
	assert.Equal(
		t,
		"https://recruiting.ultipro.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24/OpportunityDetail?opportunityId="+first.JobID,
		first.URL,
	)
	assertSearchErr(t, a, mockUltiProSlug, SearchParams{Page: math.MaxInt}, "too large")
	assert.Equal(t, []string{"Hybrid", "Onsite", "Remote"}, mustFilters(t, a, mockUltiProSlug)["location_type"])
	assert.NotEmpty(t, mustSearch(t, a, mockUltiProSlug, SearchParams{Filters: FilterSet{"department": {"Finance"}}}).Jobs)

	for _, tc := range []struct {
		f   FilterSet
		err string
	}{
		{FilterSet{"schedule": {"FullTime"}}, "unknown filter key"},
		{FilterSet{"department": {"Nonexistent Department"}}, `filter value "Nonexistent Department" not found`},
		{FilterSet{"location_type": {"nowhere"}}, "Hybrid, Onsite, Remote"},
	} {
		assertSearchErr(t, a, mockUltiProSlug, SearchParams{Filters: tc.f}, tc.err)
	}
}

func TestUltiProRecordedFiltersAndDetail500(t *testing.T) {
	type recFilter struct {
		FieldName int
		Values    []string
	}
	var calls int
	var lastFilters []recFilter
	mux := http.NewServeMux()
	mux.HandleFunc("/JobBoardViewMore/ViewMoreJobCategories", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"categories":[{"Id":"cat-eng","DisplayName":"Engineering"},{"Id":"cat-sales","DisplayName":"Sales"}],"totalCount":2}`))
	})
	mux.HandleFunc("/JobBoardViewMore/ViewMorePhysicalLocations", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"locations":[{"Id":"loc-austin","LocalizedDescription":"US/Austin"},{"Id":"loc-houston","LocalizedDescription":"US/Houston"},{"Id":"loc-tokyo","LocalizedDescription":"Japan/Tokyo"}],"totalCount":3}`))
	})
	mux.HandleFunc("/JobBoardView/LoadSearchResults", func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			OpportunitySearch struct {
				Filters []recFilter
			}
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		lastFilters = body.OpportunitySearch.Filters
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"opportunities":[],"totalCount":0}`))
	})
	mux.HandleFunc("/OpportunityDetail", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a := NewUltiProAdapter(testHTTP)
	a.baseURL = func(ultipro.CareersSite) string { return srv.URL }

	for _, tc := range []struct {
		p         SearchParams
		wantField int
		wantVals  []string
	}{
		{SearchParams{Filters: FilterSet{"department": {"Engineering", "Sales"}}}, 5, []string{"cat-eng", "cat-sales"}},
		{SearchParams{Filters: FilterSet{"location_type": {"Hybrid", "Onsite"}}}, 37, []string{"0", "1"}},
		{SearchParams{Location: "Remote"}, 37, []string{"2"}},
		{SearchParams{Location: "remote", Filters: FilterSet{"location_type": {"Remote", "Hybrid"}}}, 37, []string{"2"}},
		{SearchParams{Location: "US"}, 4, []string{"loc-austin", "loc-houston"}},
	} {
		mustSearch(t, a, mockUltiProSlug, tc.p)
		require.Len(t, lastFilters, 1)
		assert.Equal(t, tc.wantField, lastFilters[0].FieldName)
		assert.ElementsMatch(t, tc.wantVals, lastFilters[0].Values)
	}

	calls = 0
	assert.Equal(
		t,
		0,
		mustSearch(t, a, mockUltiProSlug, SearchParams{Location: "remote", Filters: FilterSet{"location_type": {"Onsite"}}}).TotalCount,
	)
	assertSearchErr(
		t,
		a,
		mockUltiProSlug,
		SearchParams{Location: "remote", Filters: FilterSet{"location_type": {"nowhere"}}},
		`filter value "nowhere" not found`,
	)
	assertSearchErr(t, a, mockUltiProSlug, SearchParams{Location: "remote", Filters: FilterSet{"schedule": {"FullTime"}}}, "unknown filter key")
	assertSearchErr(t, a, mockUltiProSlug, SearchParams{Location: "Nowhereville"}, `no location matching "Nowhereville"`)
	assert.Equal(t, 0, calls)

	_, err := a.Detail(t.Context(), mockUltiProSlug, ultipro.MockOpportunityID)
	require.ErrorContains(t, err, "500")
	assert.NotContains(t, err.Error(), "not found")
}
