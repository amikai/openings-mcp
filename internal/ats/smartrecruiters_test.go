package ats

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/smartrecruiters"
)

func testSmartRecruitersAdapter(t *testing.T) (*SmartRecruitersAdapter, *[]string) {
	t.Helper()
	mock := smartrecruiters.NewMockServer()
	t.Cleanup(mock.Close)
	proxy, urls := recordingQueryProxy(t, mock.URL)
	a, err := NewSmartRecruitersAdapter(proxy.URL, testHTTP)
	require.NoError(t, err)
	return a, urls
}

type srTestPosting struct {
	id       string
	title    string
	location string
	remote   bool
}

// smartRecruitersSearchServer serves query-specific OR candidate sets and
// honors limit/offset, so adapter tests exercise residual filtering and
// multi-page collection without depending on live postings.
func smartRecruitersSearchServer(t *testing.T, byQuery map[string][]srTestPosting, totalOverrides map[string]int) (*SmartRecruitersAdapter, *[]string) {
	t.Helper()
	var urls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		urls = append(urls, r.URL.String())
		q := r.URL.Query()
		postings := slices.Clone(byQuery[q.Get("q")])
		if slices.Equal(q["locationType"], []string{"REMOTE"}) {
			postings = slices.DeleteFunc(postings, func(p srTestPosting) bool { return !p.remote })
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		start, end := min(offset, len(postings)), min(offset+limit, len(postings))
		content := mapSlice(postings[start:end], func(p srTestPosting) map[string]any {
			return map[string]any{
				"id":           p.id,
				"name":         p.title,
				"releasedDate": "2026-07-10T12:00:00Z",
				"location":     map[string]any{"fullLocation": p.location, "remote": p.remote},
			}
		})
		total := len(postings)
		if ov, ok := totalOverrides[q.Get("q")]; ok {
			total = ov
		}
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"totalFound": total,
			"limit":      limit,
			"offset":     offset,
			"content":    content,
		}))
	}))
	t.Cleanup(srv.Close)
	a, err := NewSmartRecruitersAdapter(srv.URL, testHTTP)
	require.NoError(t, err)
	return a, &urls
}

func TestSmartRecruitersContract(t *testing.T) {
	a, urls := testSmartRecruitersAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "smartrecruiters", adapter: a, rosterLen: len(smartrecruiters.Companies), rosterLower: true,
		rosterCheck: map[string]string{"equinox": ""}, buildRegistry: true, hostPattern: true,
		parseURLs: []urlCase{
			{"https://jobs.smartrecruiters.com/Equinox", "equinox"},
			{"https://jobs.smartrecruiters.com/Equinox/744000137225639-female-locker-room-associate-houston", "equinox"},
			{"https://jobs.smartrecruiters.com/SomeUnknownCo", "someunknownco"},
			{"https://jobs.smartrecruiters.com/", ""}, {"https://jobs.lever.co/acme", ""},
		},
		slug: "equinox", searchTotal: 662,
		firstJob: &JobSummary{
			JobID:    "744000137225639",
			Title:    "Female Locker Room Associate, Houston",
			Location: "Houston, TX, United States",
			PostedAt: "2026-07-10",
			URL:      "https://jobs.smartrecruiters.com/Equinox/744000137225639",
		},
		detailID: "744000137225639", detail: &JobDetail{
			JobID:    "744000137225639",
			Title:    "Female Locker Room Associate, Houston",
			Company:  "Equinox",
			Location: "Houston, TX, United States",
			PostedAt: "2026-07-10",
			URL:      "https://jobs.smartrecruiters.com/Equinox/744000137225639-female-locker-room-associate-houston",
		},
		detailNoHTML: true, detailContains: []string{"Company Description:", "Job Description:", "Qualifications:", "Additional Information:"},
		detailNotFoundID: "000000000000", detailNotFound: "pass a job_id exactly as returned by the job search",
	})

	fs := mustFilters(t, a, "equinox")
	assert.Equal(t, []string{"Hybrid", "Onsite", "Remote"}, fs["location_type"])
	assert.Len(t, fs["department"], 57)
	assert.NotContains(t, fs["department"], "Club - Pilot PT")
	assert.True(t, slices.IsSorted(fs["department"]))

	cat := newSmartRecruitersDepartmentCatalog([]smartRecruitersDepartment{
		{id: "1", label: " Sales "},
		{id: "2", label: "sales"},
		{id: "3", label: "Engineering"},
	})
	assert.Equal(t, []string{"Engineering", "Sales"}, cat.labels)
	assert.Equal(t, []string{"1", "2"}, cat.idsByLabel["sales"])

	*urls = nil
	assert.Equal(t, 3, mustSearch(t, a, "equinox", SearchParams{Page: 3}).Page)
	assert.Equal(t, "40", lastQueryParams(t, *urls).Get("offset"))
	assertSearchErr(t, a, "equinox", SearchParams{Page: math.MaxInt}, "too large")

	*urls = nil
	mustSearch(t, a, "equinox", SearchParams{Filters: FilterSet{"department": {"Club - Staff", "club - sales"}}})
	// Comma-joined ids OR together (verified live against Equinox).
	assert.Equal(t, "660916,660882", lastQueryParams(t, *urls).Get("department"))

	*urls = nil
	mustSearch(t, a, "equinox", SearchParams{Filters: FilterSet{"location_type": {"Remote", "hybrid"}}})
	require.Len(t, *urls, 1)
	assert.Equal(t, []string{"REMOTE", "HYBRID"}, lastQueryParams(t, *urls)["locationType"])

	for _, tc := range []struct {
		f   FilterSet
		err string
	}{
		{FilterSet{"office": {"HQ"}}, `unknown filter key "office"; valid keys: department, location_type`},
		{FilterSet{"department": {"Nonexistent Dept"}}, "…"},
		{FilterSet{"location_type": {"underwater"}}, `filter value "underwater" not found for "location_type"; available: Hybrid, Onsite, Remote`},
	} {
		assertSearchErr(t, a, "equinox", SearchParams{Filters: tc.f}, tc.err)
	}
	assert.Equal(t, 0, mustSearch(t, a, smartrecruiters.MockUnknownCompany, SearchParams{}).TotalCount)
	assertRegistryResolves(t, a, map[string]string{"Equinox": "equinox", "https://jobs.smartrecruiters.com/SomeUnknownCo": "someunknownco"})
}

func TestSmartRecruitersResidualFilteringAndDetailFallback(t *testing.T) {
	a, urls := smartRecruitersSearchServer(t, map[string][]srTestPosting{
		"trainer": {
			{id: "a", title: "Personal Trainer", location: "Los Angeles, CA"},
			{id: "b", title: "Personal Trainer", location: "Houston, TX"},
			{id: "c", title: "Front Desk Associate", location: "Trainer, PA"},
		},
		"Houston": {
			{id: "a", title: "Front Desk Associate", location: "Houston, TX"},
			{id: "b", title: "Personal Trainer", location: "Houston, TX"},
			{id: "c", title: "Houston Support Specialist", location: "Chicago, IL"},
		},
		"": {
			{id: "remote", title: "Rider Growth Analyst", location: "Philippines", remote: true},
			{id: "onsite", title: "Remote Operations Manager", location: "Berlin, Germany"},
		},
	}, nil)

	assert.Equal(t, []string{"a", "b"}, jobIDs(mustSearch(t, a, "equinox", SearchParams{Query: "trainer"}).Jobs))
	assert.Equal(t, []string{"a", "b"}, jobIDs(mustSearch(t, a, "equinox", SearchParams{Location: "  Houston  "}).Jobs))

	aAND, urlsAND := smartRecruitersSearchServer(t, map[string][]srTestPosting{
		"trainer": {
			{id: "a", title: "Personal Trainer", location: "Los Angeles, CA"},
			{id: "b", title: "Personal Trainer", location: "Houston, TX"},
			{id: "c", title: "Front Desk Associate", location: "Trainer, PA"},
		},
		"Houston": {
			{id: "b", title: "Personal Trainer", location: "Houston, TX"},
			{id: "d", title: "Front Desk Associate", location: "Houston, TX"},
		},
	}, nil)
	resAND := mustSearch(t, aAND, "equinox", SearchParams{Query: "trainer", Location: "Houston"})
	assert.Equal(t, []string{"b"}, jobIDs(resAND.Jobs))
	assert.Equal(t, 1, resAND.TotalCount)
	assert.Equal(t, 1, resAND.TotalPages)
	require.Len(t, *urlsAND, 2, "the smaller location candidate page should be reused")
	queries := []string{lastQueryParams(t, (*urlsAND)[:1]).Get("q"), lastQueryParams(t, (*urlsAND)[1:]).Get("q")}
	assert.ElementsMatch(t, []string{"trainer", "Houston"}, queries)
	assert.NotContains(t, queries, "trainer Houston")

	*urls = nil
	assert.Equal(t, []string{"remote"}, jobIDs(mustSearch(t, a, "deliveryhero", SearchParams{Location: "  remote  "}).Jobs))
	assert.Equal(t, []string{"REMOTE"}, lastQueryParams(t, *urls)["locationType"])

	aRem, urlsRem := smartRecruitersSearchServer(
		t,
		map[string][]srTestPosting{"trainer": {
			{id: "remote-trainer", title: "Personal Trainer", location: "PH", remote: true},
			{id: "onsite", title: "Personal Trainer", location: "NY"},
		}},
		nil,
	)
	assert.Equal(t, []string{"remote-trainer"}, jobIDs(mustSearch(t, aRem, "deliveryhero", SearchParams{Query: "trainer", Location: "remote"}).Jobs))
	assert.Equal(t, []string{"REMOTE"}, lastQueryParams(t, *urlsRem)["locationType"])

	postings := make([]srTestPosting, 0, 105)
	for i := range 25 {
		postings = append(postings, srTestPosting{
			id:       fmt.Sprintf("m-%03d", i),
			title:    "Personal Trainer",
			location: "Chicago, IL",
		})
	}
	for i := range 80 {
		postings = append(postings, srTestPosting{
			id:       fmt.Sprintf("n-%03d", i),
			title:    "Front Desk Associate",
			location: "Trainer, PA",
		})
	}
	aPage, urlsPage := smartRecruitersSearchServer(t, map[string][]srTestPosting{"trainer": postings}, nil)
	res := mustSearch(t, aPage, "equinox", SearchParams{Query: "trainer", Page: 2})
	assert.Equal(t, 25, res.TotalCount)
	assert.Len(t, res.Jobs, 5)
	assert.Equal(t, "100", lastQueryParams(t, (*urlsPage)[1:]).Get("offset"))

	aCap, _ := smartRecruitersSearchServer(
		t,
		map[string][]srTestPosting{"common": {{id: "a", title: "Common Role"}}},
		map[string]int{"common": maxSmartRecruitersCandidates + 1},
	)
	assertSearchErr(t, aCap, "equinox", SearchParams{Query: "common"}, "search is too broad")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": "posting-without-url", "name": "Role without postingUrl"})
	}))
	t.Cleanup(srv.Close)
	aDet, err := NewSmartRecruitersAdapter(srv.URL, testHTTP)
	require.NoError(t, err)
	assert.Equal(t, "https://jobs.smartrecruiters.com/Equinox/posting-without-url", mustDetail(t, aDet, "equinox", "posting-without-url").URL)
}
