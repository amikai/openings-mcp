package dayforce

import (
	"cmp"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/roster"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T) (*BoardClient, string, *http.Client) {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewBoardClient(srv.URL, srv.Client())
	require.NoError(t, err)
	return c, srv.URL, srv.Client()
}

func sr(ns, board string, start int, text string) SearchRequest {
	r := SearchRequest{ClientNamespace: ns, JobBoardCode: cmp.Or(board, "CANDIDATEPORTAL"), CultureCode: "en-US"}
	if start > 0 {
		r.PaginationStart = NewOptInt(start)
	}
	if text != "" {
		r.SearchText = NewOptString(text)
	}
	return r
}

func TestSearchAndCSRF(t *testing.T) {
	c, baseURL, hc := newTestClient(t)
	ctx := t.Context()

	p1, err := c.Search(ctx, sr("pca", "", 0, ""))
	require.NoError(t, err)
	assert.Equal(t, []int{352, 0, 25, len(p1.JobPostings)}, []int{p1.MaxCount, p1.Offset, p1.Count, 25})
	first := p1.JobPostings[0]
	assert.Equal(t, 62333, first.JobPostingId)
	assert.Equal(t, "pca", first.ClientNamespace.Or(""))
	assert.Equal(t, 1, first.JobBoardId.Or(0))
	assert.Equal(t, "General Laborer- Wallula", first.JobTitle)
	assert.False(t, first.HasVirtualLocation)
	assert.Equal(t, "lat:46.0960439;lng:-118.911071", first.PostingLocations[0].Coordinates)

	// Page 2 comes back with offset 25 and a job-id set disjoint from page 1, so
	// a regression that ignores paginationStart (repeating page 1) would fail.
	p2, err := c.Search(ctx, sr("pca", "", 25, ""))
	require.NoError(t, err)
	assert.Equal(t, 25, p2.Offset)
	assert.Len(t, p2.JobPostings, 25)
	for _, p := range p2.JobPostings {
		assert.False(t, slices.ContainsFunc(p1.JobPostings, func(x SearchPosting) bool { return x.JobPostingId == p.JobPostingId }))
	}

	// searchText is a real server-side filter rather than an ignored parameter:
	// the fixture's maxCount narrows from 352 to 115.
	filtered, err := c.Search(ctx, sr("pca", "", 0, "electrical engineer"))
	require.NoError(t, err)
	assert.Equal(t, 115, filtered.MaxCount)

	// A tenant whose board is not CANDIDATEPORTAL and whose jobBoardId is not 1,
	// so the non-default-board path is proven rather than assumed.
	nonDef, err := c.Search(ctx, sr("mydayforce", "alljobs", 0, ""))
	require.NoError(t, err)
	assert.Equal(t, 139, nonDef.MaxCount)
	assert.NotEmpty(t, nonDef.JobPostings)
	for _, p := range nonDef.JobPostings {
		assert.Equal(t, 8, p.JobBoardId.Or(0))
	}

	// A posting location with isoCountryCode, stateCode, and cityName all null
	// at once (a continent-level location, e.g. "Europe") decodes without
	// error. This is the crash the fixture was captured to reproduce.
	nl, err := c.Search(ctx, sr("mymilacron", "", 0, ""))
	require.NoError(t, err)
	i := slices.IndexFunc(nl.JobPostings, func(p SearchPosting) bool { return p.JobPostingId == MockNullLocationJobID })
	require.NotEqual(t, -1, i)
	loc := nl.JobPostings[i].PostingLocations[0]
	assert.Equal(t, "Europe", loc.FormattedAddress)
	assert.True(t, loc.IsoCountryCode.IsNull())
	assert.True(t, loc.StateCode.IsNull())
	assert.True(t, loc.CityName.IsNull())

	// A search row whose postingLocations array itself is null (not just a field
	// within a location) decodes as a nil slice rather than erroring.
	np, err := c.Search(ctx, sr("mymilacron", "", 25, ""))
	require.NoError(t, err)
	j := slices.IndexFunc(np.JobPostings, func(p SearchPosting) bool { return p.JobPostingId == MockNullPostingLocationsJobID })
	require.NotEqual(t, -1, j)
	assert.Nil(t, np.JobPostings[j].PostingLocations)
	assert.True(t, np.JobPostings[j].HasVirtualLocation)

	// An unknown tenant yields the typed not-found error, not a generic decode
	// failure.
	_, err = c.Search(ctx, sr("nosuchtenantxyz", "", 0, ""))
	require.ErrorIs(t, err, ErrBoardNotFound)

	// The mock enforces the same cookie+header contract as the live API at the
	// transport level, and both legs are independently required: a search with
	// no token, or a correct header without the cookie, decodes as the typed 403
	// rather than a generic decode failure or a silently-accepted request. Use
	// the bare generated Client (no jar, never fetches a token) so the request
	// genuinely carries neither.
	raw, err := NewClient(baseURL, WithClient(hc))
	require.NoError(t, err)
	for _, token := range []string{"", mockCSRFToken} {
		req := sr("pca", "", 0, "")
		res, err := raw.SearchJobPostings(ctx, &req, SearchJobPostingsParams{ClientNamespace: "pca", XCSRFTOKEN: token})
		require.NoError(t, err)
		assert.IsType(t, &SearchJobPostingsForbidden{}, res)
	}
	// BoardClient retries once with a refreshed token when its cached token no
	// longer matches.
	c.token = "stale-token"
	_, err = c.Search(ctx, sr("pca", "", 0, ""))
	require.NoError(t, err)

	base := hc.Transport
	hc.Transport = rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/jobposting/search") {
			return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader("Forbidden")), Header: http.Header{}, Request: r}, nil
		}
		return base.RoundTrip(r)
	})
	persist, err := NewBoardClient(baseURL, hc)
	require.NoError(t, err)
	_, err = persist.Search(ctx, sr("pca", "", 0, ""))
	require.ErrorIs(t, err, ErrCSRFRequired)
}

func TestJobAttributesSiteInfoAndCompanies(t *testing.T) {
	c, _, _ := newTestClient(t)
	ctx := t.Context()

	res, err := c.Job(ctx, "pca", "en-US", 1, MockJobID)
	require.NoError(t, err)
	assert.Equal(t, MockJobID, res.JobPostingId)
	assert.Equal(t, "Electrical Engineering Co Op/Intern - All Mills", res.JobTitle)
	assert.Len(t, res.JobPostingAttributes, 3)
	assert.Equal(t, 40.7967244, res.PostingLocations[0].Coordinates.Lat)
	s, ok := res.JobPostingAttributes[0].Value.GetString()
	require.True(t, ok)
	require.Equal(t, "Salary", s)
	f, ok := res.JobPostingAttributes[1].Value.GetFloat64()
	require.True(t, ok)
	require.Equal(t, 25.0, f)

	// A detail response with isoCurrencyRegion: null and a zero-length (not null)
	// postingLocations decodes without error: jdemea's real shape for a posting
	// with no location at all and hasVirtualLocation: false.
	nc, err := c.Job(ctx, "jdemea", "en-US", 1, MockNullCurrencyJobID)
	require.NoError(t, err)
	assert.True(t, nc.IsoCurrencyRegion.IsNull())
	assert.False(t, nc.HasVirtualLocation)
	assert.NotNil(t, nc.PostingLocations)
	assert.Empty(t, nc.PostingLocations)

	// jobDescriptionHeader: null decodes without error: ara posting 8's real
	// shape when only jobDescription is present.
	nh, err := c.Job(ctx, "ara", "en-US", 1, MockNullDescriptionHeaderJobID)
	require.NoError(t, err)
	assert.True(t, nh.JobPostingContent.JobDescriptionHeader.IsNull())
	assert.False(t, nh.JobPostingContent.JobDescription.IsNull())

	// A jobPostingAttributes entry with a boolean value (TravelRequired, type
	// "bool") decodes without error, a shape JobPostingAttributeValue
	// (originally string|number only) missed.
	ba, err := c.Job(ctx, "mymilacron", "en-US", 1, MockBoolAttributeJobID)
	require.NoError(t, err)
	k := slices.IndexFunc(ba.JobPostingAttributes, func(a JobPostingAttribute) bool { return a.Name == "TravelRequired" })
	require.NotEqual(t, -1, k)
	b, ok := ba.JobPostingAttributes[k].Value.GetBool()
	require.True(t, ok)
	require.True(t, b)

	// The mock (and hence the client's ErrJobNotFound path) honors ns/jobBoardId,
	// not just postingId: a valid posting id requested under a different
	// tenant's namespace/board 404s rather than returning "pca"'s fixture.
	for _, nf := range []struct {
		ns      string
		boardID int
		jobID   int
	}{{"pca", 1, MockNotFoundJobID}, {"mydayforce", 8, MockJobID}} {
		_, err = c.Job(ctx, nf.ns, "en-US", nf.boardID, nf.jobID)
		require.ErrorIs(t, err, ErrJobNotFound)
	}

	depts, err := c.Departments(ctx, "pca", 1, "en-US")
	require.NoError(t, err)
	assert.Len(t, depts.PostingAttributesAttributesList, 58)
	assert.Equal(t, PostingAttribute{AttributeId: 290, AttributeValue: "4202-TRANSPORTATION"}, depts.PostingAttributesAttributesList[0])
	pc, err := c.PayClasses(ctx, "pca", 1, "en-US")
	require.NoError(t, err)
	assert.Equal(t, []PostingAttribute{{AttributeId: 1, AttributeValue: "Full-time"}}, pc.PostingAttributesAttributesList)
	pt, err := c.PayTypes(ctx, "pca", 1, "en-US")
	require.NoError(t, err)
	assert.Equal(t, []PostingAttribute{{AttributeId: 1, AttributeValue: "Hourly"}, {AttributeId: 2, AttributeValue: "Salary"}}, pt.PostingAttributesAttributesList)

	info, err := c.SiteInfo(ctx, "pca", "CANDIDATEPORTAL", "en-US")
	require.NoError(t, err)
	assert.Equal(t, &SiteInfo{JobBoardId: 1, ClientNamespace: "pca", JobBoardCode: "candidateportal", CultureCode: "en-US"}, info)
	// An xref with an extra path segment doesn't match the mock's site-info
	// route, so the default mux 404 exercises SiteInfo's status check.
	_, err = c.SiteInfo(ctx, "pca", "no/such/page", "en-US")
	require.Error(t, err)

	wrap := func(q string) string {
		return `<html><body><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"dehydratedState":{"queries":[` + q + `]}}}}</script></body></html>`
	}
	// parseSiteInfoDoc rejects a site-info query whose jobBoardId is absent or
	// zero, rather than returning a board whose detail and posting-attribute
	// calls would all address jobBoardId 0. It also fails, instead of
	// zero-valuing, when __NEXT_DATA__ is missing or carries no site-info query.
	for _, tc := range []struct {
		name    string
		html    string
		wantErr string
		wantID  int
	}{
		{"missing jobBoardId", wrap(`{"queryKey":["site-info"],"state":{"data":{"jobBoardId":0}}}`), "missing jobBoardId", 0},
		{"null clientId", wrap(`{"queryKey":["site-info"],"state":{"data":{"jobBoardId":1,"clientId":null}}}`), "", 1},
		{"missing next data", `<html><body>not a dayforce page</body></html>`, "not found", 0},
		{"missing site-info query", wrap(`{"queryKey":["something-else"],"state":{"data":{}}}`), "no site-info query", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := goquery.NewDocumentFromReader(strings.NewReader(tc.html))
			require.NoError(t, err)
			got, err := parseSiteInfoDoc(doc)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantID, got.JobBoardId)
		})
	}

	require.NotEmpty(t, Companies)
	for i, co := range Companies {
		assert.NotEmpty(t, co.Name)
		assert.NotEmpty(t, co.Namespace)
		assert.NotEmpty(t, co.JobBoardCode)
		assert.Positive(t, co.JobBoardID)
		assert.Equal(t, cmp.Or(co.CultureCode, defaultCultureCode), co.Culture())
		assert.Equal(t, co, CompaniesBySlug[strings.ToLower(co.Slug())])
		// Sorted by name.
		assert.True(t, i == 0 || Companies[i-1].Name <= co.Name)
	}
	for _, tc := range []struct{ name, yaml, want string }{
		{
			"missing namespace",
			"- {company: X, namespace: '', job_board_code: CANDIDATEPORTAL, job_board_id: 1}\n",
			"namespace is required",
		},
		{
			"missing board code",
			"- {company: X, namespace: x, job_board_code: '', job_board_id: 1}\n",
			"job_board_code is required",
		},
		{
			"bad board id",
			"- {company: X, namespace: x, job_board_code: CANDIDATEPORTAL, job_board_id: 0}\n",
			"job_board_id must be > 0",
		},
		{
			"dup slug",
			"- {company: X, namespace: dup, job_board_code: CANDIDATEPORTAL, job_board_id: 1}\n" +
				"- {company: Y, namespace: DUP, job_board_code: CANDIDATEPORTAL, job_board_id: 1}\n",
			"duplicate slug",
		},
		{
			"dup name",
			"- {company: X, namespace: a, job_board_code: CANDIDATEPORTAL, job_board_id: 1}\n" +
				"- {company: x, namespace: b, job_board_code: CANDIDATEPORTAL, job_board_id: 1}\n",
			"duplicate company name",
		},
		{
			"dup name punct",
			"- {company: Foo Inc., namespace: a, job_board_code: CANDIDATEPORTAL, job_board_id: 1}\n" +
				"- {company: foo inc, namespace: b, job_board_code: CANDIDATEPORTAL, job_board_id: 1}\n",
			"duplicate company name",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := roster.Load([]byte(tc.yaml), companySpec)
			require.ErrorContains(t, err, tc.want)
		})
	}
	co := Company{Name: "X", Namespace: "mydayforce", JobBoardCode: "ALLJOBS", JobBoardID: 8}
	assert.Equal(t, "mydayforce-alljobs", co.Slug())
	co.JobBoardCode = "CANDIDATEPORTAL"
	assert.Equal(t, []string{"mydayforce", "en-US"}, []string{co.Slug(), co.Culture()})
	co.CultureCode = "fr-CA"
	assert.Equal(t, "fr-CA", co.Culture())
	for slug, culture := range map[string]string{
		"ausredcross":  "en-AU",
		"cht":          "en-NZ",
		"cmhr":         "en-CA",
		"costa":        "en-GB",
		"eldoradogold": "fr-CA",
	} {
		rc, ok := CompaniesBySlug[slug]
		require.True(t, ok, "slug %q", slug)
		require.Equal(t, culture, rc.CultureCode, "slug %q", slug)
		require.Equal(t, culture, rc.Culture(), "slug %q", slug)
	}
}
