package ats

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/workable"
)

func testWorkableAdapter(t *testing.T) *WorkableAdapter {
	t.Helper()
	mock := workable.NewMockServer()
	t.Cleanup(mock.Close)
	a, err := NewWorkableAdapter(mock.URL, testHTTP)
	require.NoError(t, err)
	return a
}

type workableTestJob struct {
	shortcode  string
	title      string
	department string
	location   string
	body       string
	// locations are secondary places (city/region/country); when set, the
	// mock emits both location and locations[] so multi-site rendering can
	// be asserted.
	locations []map[string]string
	remote    bool
}

// workableSearchBody is the decoded shape of one recorded search request, so
// tests can assert what the adapter sent upstream (the API is body-driven,
// unlike SmartRecruiters' query strings).
type workableSearchBody struct {
	Query      string
	Token      string
	Location   []map[string]string
	Department []int
	Remote     []string
	Workplace  []string
	Worktype   []string
}

const workableTestFacetsJSON = `{"locations":[{"country":"Greece","countryCode":"GR","region":"Attica","city":"Athens","display":"Athens, Greece"},{"country":"United States","countryCode":"US","display":"United States"}],"departments":[{"id":1,"name":"Engineering","filter":[1,2],"count":3,"parent_id":null}],"worktypes":["full"],"remotes":[false,true],"workplaces":["on_site","remote"]}`

// workableSearchServer serves query-specific OR candidate sets with real
// cursor pagination (tokens encode the next offset) plus static facets and
// per-job detail bodies, so adapter tests exercise residual filtering,
// description enrichment, and multi-page collection without live jobs.
func workableSearchServer(t *testing.T, byQuery map[string][]workableTestJob, totalOverrides map[string]int) (*WorkableAdapter, *[]workableSearchBody) {
	t.Helper()
	var bodies []workableSearchBody
	byCode := map[string]workableTestJob{}
	for _, jobs := range byQuery {
		for _, j := range jobs {
			byCode[j.shortcode] = j
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/accounts/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/jobs/filters") {
			fmt.Fprint(w, workableTestFacetsJSON)
			return
		}
		var body workableSearchBody
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
			return
		}
		bodies = append(bodies, body)
		jobs := slices.Clone(byQuery[body.Query])
		if slices.Equal(body.Remote, []string{"true"}) {
			jobs = slices.DeleteFunc(jobs, func(j workableTestJob) bool { return !j.remote })
		}
		off, _ := strconv.Atoi(body.Token)
		start, end := min(off, len(jobs)), min(off+workableUpstreamPageSize, len(jobs))
		results := make([]map[string]any, 0, end-start)
		for _, j := range jobs[start:end] {
			row := map[string]any{
				"id":         1,
				"shortcode":  j.shortcode,
				"title":      j.title,
				"remote":     j.remote,
				"location":   map[string]any{"display": j.location},
				"published":  "2026-07-10T00:00:00.000Z",
				"department": []string{j.department},
			}
			if len(j.locations) > 0 {
				row["locations"] = mapSlice(j.locations, func(l map[string]string) map[string]any {
					e := map[string]any{"hidden": false}
					for k, v := range l {
						e[k] = v
					}
					return e
				})
			}
			results = append(results, row)
		}
		total := len(jobs)
		if ov, ok := totalOverrides[body.Query]; ok {
			total = ov
		}
		rsp := map[string]any{"total": total, "results": results}
		if end < len(jobs) {
			rsp["nextPage"] = strconv.Itoa(end)
		}
		assert.NoError(t, json.NewEncoder(w).Encode(rsp))
	})
	mux.HandleFunc("/api/v2/accounts/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		j, ok := byCode[parts[len(parts)-1]]
		if len(parts) < 6 || !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// Nil locations encode as JSON null, which ogen rejects; always emit
		// an array so residual enrichment can decode every candidate.
		locs := j.locations
		if locs == nil {
			locs = []map[string]string{}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"id": 1, "shortcode": j.shortcode, "title": j.title, "description": "<p>" + j.body + "</p>",
			"location": map[string]any{"display": j.location}, "locations": locs, "published": "2026-07-10T00:00:00.000Z", "department": []string{j.department},
		}))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a, err := NewWorkableAdapter(srv.URL, testHTTP)
	require.NoError(t, err)
	return a, &bodies
}

func TestWorkableContract(t *testing.T) {
	a := testWorkableAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "workable", adapter: a, rosterLen: len(workable.Companies), rosterLower: true,
		rosterCheck: map[string]string{"blueground": ""}, buildRegistry: true, hostPattern: true,
		parseURLs: []urlCase{
			{"https://apply.workable.com/blueground", "blueground"},
			{"https://apply.workable.com/blueground/", "blueground"},
			{"https://apply.workable.com/blueground/j/B02DA69C8F/", "blueground"},
			{"https://apply.workable.com/some-unknown-co", "some-unknown-co"},
			{"https://apply.workable.com/api/v3/accounts/blueground/jobs", ""},
			{"https://apply.workable.com/", ""}, {"https://jobs.lever.co/acme", ""},
		},
		slug: "blueground", searchTotal: 29, searchJobsLen: 20,
		firstJob: &JobSummary{
			JobID:    "264C395E51",
			Title:    "Senior Performance Marketing Strategist",
			Location: "Athens, Greece",
			PostedAt: "2026-07-14",
			URL:      "https://apply.workable.com/blueground/j/264C395E51/",
		},
		detailID: "B02DA69C8F", detail: &JobDetail{
			JobID:    "B02DA69C8F",
			Title:    "Senior Software Engineer, iOS",
			Company:  "Blueground",
			Location: "Athens, Greece",
			PostedAt: "2026-07-14",
			URL:      "https://apply.workable.com/blueground/j/B02DA69C8F/",
		},
		detailNoHTML: true, detailContains: []string{"Description:", "Redefining how people live"},
		detailNotFoundID: "0000000000", detailNotFound: "pass a job_id exactly as returned by the job search",
		unknownSlug: workable.MockUnknownCompany, unknownSlugErr: "not found",
	})

	fs := mustFilters(t, a, "blueground")
	assert.Equal(t, []string{"City Core", "Shared Services"}, fs["department"])
	assert.Equal(t, []string{"hybrid", "on_site", "remote"}, fs["workplace"])
	assert.Equal(t, []string{"contract", "full", "temporary"}, fs["worktype"])

	res := mustSearch(t, a, "blueground", SearchParams{})
	assert.Equal(t, 2, res.TotalPages)
	// The 11th job must come from the second cursor page.
	assert.Equal(t, "9D3D73F77D", res.Jobs[10].JobID)

	d := mustDetail(t, a, "blueground", "B02DA69C8F")
	assert.NotContains(t, d.Description, "Requirements:")
	assert.NotContains(t, d.Description, "Benefits:")
	assertRegistryResolves(t, a, map[string]string{"Blueground": "blueground", "https://apply.workable.com/some-unknown-co/": "some-unknown-co"})
}

func TestWorkableSearchResidualLocationsAndPagination(t *testing.T) {
	a, bodies := workableSearchServer(t, map[string][]workableTestJob{
		"": {
			{
				shortcode: "remote",
				title:     "Rider Growth Analyst",
				location:  "Athens, Greece",
				remote:    true,
				locations: []map[string]string{{"country": "Greece", "city": "Athens"}, {"country": "United Kingdom", "city": "London"}},
			},
			{shortcode: "onsite", title: "Remote Operations Manager", location: "Berlin, Germany"},
		},
		"trainer": {
			{shortcode: "a", title: "Personal Trainer", location: "Athens, Greece"},
			{shortcode: "b", title: "Personal Trainer", location: "Houston"},
			// Upstream OR-matched this via location text only; the unified
			// Query semantics exclude it even after detail enrichment.
			{shortcode: "c", title: "Front Desk Associate", location: "Trainer, PA", body: "front desk duties"},
		},
		"engineer": {
			{shortcode: "title-hit", title: "Software Engineer", location: "Athens"},
			{shortcode: "body-hit", title: "Maintenance Technician", location: "San Jose", body: "Support the engineering team with lab equipment."},
			{shortcode: "noise", title: "SEO Senior Associate", location: "Athens", body: "Drive organic search growth."},
		},
	}, nil)

	assert.Equal(t, []string{"a", "b"}, jobIDs(mustSearch(t, a, "acme", SearchParams{Query: "trainer"}).Jobs))
	assert.Equal(t, []string{"title-hit", "body-hit"}, jobIDs(mustSearch(t, a, "acme", SearchParams{Query: "engineer"}).Jobs))
	assert.Equal(t, "Athens, Greece; London, United Kingdom", mustSearch(t, a, "acme", SearchParams{}).Jobs[0].Location)

	assert.Equal(t, "Athens, Greece; London, United Kingdom", workableJobLocation(
		workable.NewOptLocation(workable.Location{
			Display: workable.NewOptNilString("Athens, Greece"),
			Country: workable.NewOptNilString("Greece"),
			Region:  workable.NewOptNilString("Attica"),
			City:    workable.NewOptNilString("Athens"),
		}),
		[]workable.Location{
			{
				Country: workable.NewOptNilString("Greece"),
				Region:  workable.NewOptNilString("Attica"),
				City:    workable.NewOptNilString("Athens"),
				Hidden:  workable.NewOptBool(false),
			},
			{Country: workable.NewOptNilString("United Kingdom"), City: workable.NewOptNilString("London"), Hidden: workable.NewOptBool(false)},
			{Country: workable.NewOptNilString("Germany"), City: workable.NewOptNilString("Stuttgart"), Hidden: workable.NewOptBool(true)},
		},
	))

	*bodies = nil
	assert.Equal(t, "remote", mustSearch(t, a, "acme", SearchParams{Location: "  remote  "}).Jobs[0].JobID)
	assert.Equal(t, []string{"true"}, (*bodies)[0].Remote)

	*bodies = nil
	mustSearch(t, a, "acme", SearchParams{Location: "athens"})
	assert.Equal(t, map[string]string{
		"country": "Greece",
		"region":  "Attica",
		"city":    "Athens",
	}, (*bodies)[0].Location[0])

	*bodies = nil
	empty := mustSearch(t, a, "acme", SearchParams{Location: "atlantis", Page: 3})
	assert.Equal(t, 0, empty.TotalCount)
	assert.Equal(t, 3, empty.Page)
	assert.Empty(t, *bodies)

	aAND, bAND := workableSearchServer(t, map[string][]workableTestJob{
		"trainer": {
			{shortcode: "a", title: "Personal Trainer", location: "Athens, Greece"},
			// Location-only query hit, excluded locally even though the
			// structured Athens filter kept it.
			{shortcode: "b", title: "Front Desk Associate", location: "Trainer Street, Athens"},
		},
	}, nil)
	res := mustSearch(t, aAND, "acme", SearchParams{Query: "trainer", Location: "athens"})
	assert.Equal(t, []string{"a"}, jobIDs(res.Jobs))
	assert.Equal(t, "Athens", (*bAND)[0].Location[0]["city"])

	*bodies = nil
	mustSearch(t, a, "acme", SearchParams{Filters: FilterSet{"department": {"engineering"}}})
	// The facet's filter id set (self plus descendants), not the bare id.
	assert.Equal(t, []int{1, 2}, (*bodies)[0].Department)

	for _, tc := range []struct {
		f   FilterSet
		err string
	}{
		{FilterSet{"office": {"HQ"}}, `unknown filter key "office"; valid keys: department, workplace, worktype`},
		{FilterSet{"department": {"Nonexistent Dept"}}, `filter value "Nonexistent Dept" not found for "department"; available: Engineering`},
		{FilterSet{"workplace": {"underwater"}}, `filter value "underwater" not found for "workplace"; available: on_site, remote`},
		{FilterSet{"worktype": {"gig"}}, `filter value "gig" not found for "worktype"; available: full`},
	} {
		assertSearchErr(t, a, "acme", SearchParams{Filters: tc.f}, tc.err)
	}

	// Residual pagination, candidate cap, and cursor pagination.
	jobs := make([]workableTestJob, 0, 105)
	for i := range 25 {
		jobs = append(jobs, workableTestJob{
			shortcode: fmt.Sprintf("m-%03d", i),
			title:     "Personal Trainer",
			location:  "Chicago",
		})
	}
	for i := range 80 {
		jobs = append(jobs, workableTestJob{
			shortcode: fmt.Sprintf("n-%03d", i),
			title:     "Front Desk Associate",
			location:  "Trainer, PA",
		})
	}
	aRes, bRes := workableSearchServer(t, map[string][]workableTestJob{"trainer": jobs}, nil)
	res = mustSearch(t, aRes, "acme", SearchParams{Query: "trainer", Page: 2})
	assert.Equal(t, 25, res.TotalCount)
	assert.Len(t, res.Jobs, 5)
	// The whole 105-job candidate set is 11 cursor pages.
	assert.Len(t, *bRes, 11)

	aCap, _ := workableSearchServer(
		t,
		map[string][]workableTestJob{"common": {{shortcode: "a", title: "Common Role"}}},
		map[string]int{"common": maxWorkableCandidates + 1},
	)
	assertSearchErr(t, aCap, "acme", SearchParams{Query: "common"}, strconv.Itoa(maxWorkableCandidates+1))

	pJobs := make([]workableTestJob, 50)
	for i := range pJobs {
		pJobs[i] = workableTestJob{
			shortcode: fmt.Sprintf("job-%03d", i),
			title:     "Role",
			location:  "Athens",
		}
	}
	aPg, bPg := workableSearchServer(t, map[string][]workableTestJob{"": pJobs}, nil)
	res = mustSearch(t, aPg, "acme", SearchParams{Page: 2})
	assert.Equal(t, "job-020", res.Jobs[0].JobID)
	assert.Len(t, *bPg, 4)
	assert.Empty(t, mustSearch(t, aPg, "acme", SearchParams{Page: 9}).Jobs)
	assertSearchErr(t, aPg, "acme", SearchParams{Page: math.MaxInt}, "too large")
}
