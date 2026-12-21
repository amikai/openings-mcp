package ats

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testHTTP = &http.Client{Timeout: 5 * time.Second}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u
}

type urlCase struct {
	raw  string
	slug string
}

func assertParseURLs(t *testing.T, a interface{ ParseCareersURL(*url.URL) (string, bool) }, cases []urlCase) {
	t.Helper()
	for _, tc := range cases {
		slug, ok := a.ParseCareersURL(mustParseURL(t, tc.raw))
		assert.Equalf(t, tc.slug != "", ok, "ParseCareersURL(%q)", tc.raw)
		if tc.slug != "" {
			assert.Equalf(t, tc.slug, slug, "ParseCareersURL(%q)", tc.raw)
		}
	}
}

func recordingQueryProxy(t *testing.T, inner string) (*httptest.Server, *[]string) {
	t.Helper()
	var urls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		urls = append(urls, r.URL.String())
		req, err := http.NewRequestWithContext(r.Context(), r.Method, inner+r.URL.String(), nil)
		if !assert.NoError(t, err) {
			return
		}
		rsp, err := http.DefaultClient.Do(req)
		if !assert.NoError(t, err) {
			return
		}
		defer rsp.Body.Close()
		w.Header().Set("Content-Type", rsp.Header.Get("Content-Type"))
		w.WriteHeader(rsp.StatusCode)
		io.Copy(w, rsp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv, &urls
}

func lastQueryParams(t *testing.T, urls []string) url.Values {
	t.Helper()
	require.NotEmpty(t, urls)
	return mustParseURL(t, urls[len(urls)-1]).Query()
}

type adapterContract struct {
	name             string
	adapter          Adapter
	rosterLen        int
	rosterCheck      map[string]string
	rosterLower      bool
	buildRegistry    bool
	hostPattern      bool
	careersURLs      map[string]string
	parseURLs        []urlCase
	slug             string
	searchTotal      int
	searchJobsLen    int
	searchCheckAll   bool
	searchCheckDate  bool
	firstJob         *JobSummary
	query            string
	queryFirstTitle  string
	queryTotal       int
	location         string
	locationTotal    int
	filterKeys       []string
	filterContains   map[string][]string
	detailID         string
	detail           *JobDetail
	detailNoHTML     bool
	detailContains   []string
	detailNotFoundID string
	detailNotFound   string
	unknownSlug      string
	unknownSlugErr   string
}

func runAdapterContract(t *testing.T, c adapterContract) {
	t.Helper()
	a, ctx := c.adapter, t.Context()
	if c.name != "" {
		assert.Equal(t, c.name, a.Name())
	}
	if c.hostPattern {
		assert.Contains(t, careersHostPatternsByAdapter, a.Name())
	}
	if c.buildRegistry {
		_, err := NewRegistry(a)
		require.NoError(t, err)
	}
	if c.rosterLen != 0 || len(c.rosterCheck) > 0 || c.rosterLower {
		roster := a.Roster()
		if c.rosterLen > 0 {
			require.Len(t, roster, c.rosterLen)
		} else {
			require.NotEmpty(t, roster)
		}
		bySlug := make(map[string]string, len(roster))
		for _, co := range roster {
			assert.NotEmpty(t, co.Slug)
			assert.NotEmpty(t, co.Name)
			if c.rosterLower {
				assert.Equal(t, strings.ToLower(co.Slug), co.Slug)
				require.NotContains(t, bySlug, co.Slug)
			}
			bySlug[co.Slug] = co.Name
		}
		for slug, wantName := range c.rosterCheck {
			require.Contains(t, bySlug, slug)
			if wantName != "" {
				assert.Equal(t, wantName, bySlug[slug])
			}
		}
	}
	for slug, wantURL := range c.careersURLs {
		got, ok := a.CareersURL(slug)
		assert.Equal(t, wantURL != "", ok, slug)
		if wantURL != "" {
			assert.Equal(t, wantURL, got, slug)
		}
	}
	if len(c.parseURLs) > 0 {
		assertParseURLs(t, a, c.parseURLs)
	}
	if c.searchTotal != 0 || c.searchJobsLen > 0 || c.firstJob != nil || c.searchCheckAll {
		res, err := a.Search(ctx, c.slug, SearchParams{})
		require.NoError(t, err)
		if c.searchTotal > 0 {
			assert.Equal(t, c.searchTotal, res.TotalCount)
		} else if c.searchTotal < 0 {
			require.NotEmpty(t, res.Jobs)
		}
		if c.searchJobsLen > 0 {
			require.Len(t, res.Jobs, c.searchJobsLen)
		}
		if c.searchCheckAll {
			for _, j := range res.Jobs {
				assert.NotEmpty(t, j.JobID)
				assert.NotEmpty(t, j.Title)
				assert.NotEmpty(t, j.URL)
				if c.searchCheckDate {
					assert.NotEmpty(t, j.PostedAt)
				}
			}
		}
		if c.firstJob != nil {
			require.NotEmpty(t, res.Jobs)
			assertJobSummary(t, *c.firstJob, res.Jobs[0])
		}
	}
	if c.query != "" {
		res, err := a.Search(ctx, c.slug, SearchParams{Query: c.query})
		require.NoError(t, err)
		require.NotEmpty(t, res.Jobs)
		if c.queryTotal > 0 {
			assert.Equal(t, c.queryTotal, res.TotalCount)
		}
		if c.queryFirstTitle != "" {
			assert.Equal(t, c.queryFirstTitle, res.Jobs[0].Title)
		}
	}
	if c.location != "" {
		res, err := a.Search(ctx, c.slug, SearchParams{Location: c.location})
		require.NoError(t, err)
		require.NotEmpty(t, res.Jobs)
		if c.locationTotal > 0 {
			assert.Equal(t, c.locationTotal, res.TotalCount)
		}
	}
	if len(c.filterKeys) > 0 || len(c.filterContains) > 0 {
		fs, err := a.Filters(ctx, c.slug)
		require.NoError(t, err)
		for _, k := range c.filterKeys {
			assert.NotEmpty(t, fs[k], k)
		}
		for k, vals := range c.filterContains {
			for _, v := range vals {
				assert.Contains(t, fs[k], v)
			}
		}
	}
	if c.detailID != "" {
		d, err := a.Detail(ctx, c.slug, c.detailID)
		require.NoError(t, err)
		if c.detail != nil {
			assertJobDetail(t, *c.detail, *d)
		}
		assert.NotEmpty(t, d.Description)
		if c.detailNoHTML {
			assert.NotContains(t, d.Description, "<p")
		}
		for _, sub := range c.detailContains {
			assert.Contains(t, d.Description, sub)
		}
	}
	if c.detailNotFoundID != "" {
		_, err := a.Detail(ctx, c.slug, c.detailNotFoundID)
		require.Error(t, err)
		if c.detailNotFound != "" {
			assert.ErrorContains(t, err, c.detailNotFound)
		}
	}
	if c.unknownSlug != "" {
		_, err := a.Search(ctx, c.unknownSlug, SearchParams{})
		require.Error(t, err)
		if c.unknownSlugErr != "" {
			assert.ErrorContains(t, err, c.unknownSlugErr)
		}
	}
}

func assertEqNonEmpty(t *testing.T, pairs ...[2]string) {
	t.Helper()
	for _, p := range pairs {
		if p[0] != "" {
			assert.Equal(t, p[0], p[1])
		}
	}
}

func assertJobSummary(t *testing.T, w, g JobSummary) {
	t.Helper()
	assertEqNonEmpty(
		t,
		[2]string{w.JobID, g.JobID},
		[2]string{w.Title, g.Title},
		[2]string{w.Location, g.Location},
		[2]string{w.PostedAt, g.PostedAt},
		[2]string{w.URL, g.URL},
	)
}

func assertJobDetail(t *testing.T, w, g JobDetail) {
	t.Helper()
	assertEqNonEmpty(
		t,
		[2]string{w.JobID, g.JobID},
		[2]string{w.Title, g.Title},
		[2]string{w.Company, g.Company},
		[2]string{w.Location, g.Location},
		[2]string{w.PostedAt, g.PostedAt},
		[2]string{w.URL, g.URL},
	)
}

func assertRegistryResolves(t *testing.T, a Adapter, cases map[string]string) {
	t.Helper()
	r, err := NewRegistry(a)
	require.NoError(t, err)
	for in, wantSlug := range cases {
		res, err := r.Resolve(in)
		require.NoError(t, err, in)
		got, slug, ok := res.Single()
		require.True(t, ok, in)
		assert.Equal(t, a.Name(), got.Name(), in)
		assert.Equal(t, wantSlug, slug, in)
	}
}

func assertPaginationSweep(t *testing.T, a Adapter, slug string, total int, exactTotal bool) {
	t.Helper()
	wantPages := totalPages(total)
	var got, want []string
	for page := 1; page <= max(wantPages, 1); page++ {
		res, err := a.Search(t.Context(), slug, SearchParams{Page: page})
		require.NoError(t, err)
		if exactTotal {
			assert.Equal(t, total, res.TotalCount)
			assert.Equal(t, wantPages, res.TotalPages)
		} else if page >= wantPages {
			assert.Equal(t, total, res.TotalCount)
		} else {
			assert.Greater(t, res.TotalPages, page)
		}
		for _, j := range res.Jobs {
			got = append(got, j.JobID)
		}
	}
	for id := 1; id <= total; id++ {
		want = append(want, strconv.Itoa(id))
	}
	assert.Equal(t, want, got)
	beyond, err := a.Search(t.Context(), slug, SearchParams{Page: wantPages + 1})
	require.NoError(t, err)
	assert.Empty(t, beyond.Jobs)
	if exactTotal {
		assert.Equal(t, total, beyond.TotalCount)
	}
}

func allSearchJobs(t *testing.T, a Adapter, slug string, p SearchParams) []JobSummary {
	t.Helper()
	var jobs []JobSummary
	for page := 1; ; page++ {
		p.Page = page
		res, err := a.Search(t.Context(), slug, p)
		require.NoError(t, err)
		jobs = append(jobs, res.Jobs...)
		if page >= res.TotalPages {
			require.Len(t, jobs, res.TotalCount)
			return jobs
		}
	}
}

func jobIDs(jobs []JobSummary) []string {
	return mapSlice(jobs, func(j JobSummary) string { return j.JobID })
}

func mustSearch(t *testing.T, a Adapter, slug string, p SearchParams) *SearchResult {
	t.Helper()
	res, err := a.Search(t.Context(), slug, p)
	require.NoError(t, err)
	return res
}

func mustDetail(t *testing.T, a Adapter, slug, id string) *JobDetail {
	t.Helper()
	d, err := a.Detail(t.Context(), slug, id)
	require.NoError(t, err)
	return d
}

func mustFilters(t *testing.T, a Adapter, slug string) FilterSet {
	t.Helper()
	fs, err := a.Filters(t.Context(), slug)
	require.NoError(t, err)
	return fs
}

func assertSearchErr(t *testing.T, a Adapter, slug string, p SearchParams, sub string) {
	t.Helper()
	_, err := a.Search(t.Context(), slug, p)
	if sub != "" {
		require.ErrorContains(t, err, sub)
	} else {
		require.Error(t, err)
	}
}

func assertDetailErr(t *testing.T, a Adapter, slug, id, sub string) {
	t.Helper()
	_, err := a.Detail(t.Context(), slug, id)
	if sub != "" {
		require.ErrorContains(t, err, sub)
	} else {
		require.Error(t, err)
	}
}
