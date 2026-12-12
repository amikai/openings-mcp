package freehire

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	return c
}

func jobURL(j Job) string {
	if u, ok := j.URL.Get(); ok {
		return u.String()
	}
	return ""
}

func TestSearchJobs(t *testing.T) {
	c, ctx := newTestClient(t), t.Context()

	res, err := c.SearchJobs(ctx, SearchJobsParams{Q: NewOptString("golang"), Limit: NewOptInt(2)})
	require.NoError(t, err)
	meta, ok := res.Meta.Get()
	require.True(t, ok)
	assert.Equal(t, []int{2, 0, 2857}, []int{meta.Limit.Or(0), meta.Offset.Or(-1), meta.Total.Or(0)})
	// A clean request omits the key entirely, which is what makes its presence
	// the drift signal.
	assert.Empty(t, meta.IgnoredParams)
	require.Len(t, res.Data, 2)

	first := res.Data[0]
	assert.Equal(t, []string{
		"golang-developer-sequoiaat-jfzun3rb",
		"Golang Developer",
		"sequoiaat",
		"sequoiaat",
		"Tamil Nadu, Chennai, India",
		"freshteam",
	},
		[]string{first.PublicSlug, first.Title, first.Company, first.CompanySlug.Or(""), first.Location.Or(""), first.Source.Or("")})
	assert.False(t, first.WorkMode.Set)
	assert.Equal(t, JobIsTechTech, first.IsTech.Or(""))
	assert.Contains(t, first.Skills, "go")
	assert.Equal(t, []string{"apac"}, first.Regions)
	assert.Equal(t, []string{"in"}, first.Countries)
	assert.Equal(t, []string{"Chennai"}, first.Cities)
	assert.True(t, first.PostedAt.Set && first.PostedAt.Value.Equal(time.Date(2026, time.August, 18, 6, 55, 20, 0, time.UTC)))
	assert.Contains(t, jobURL(first), "sequoiaat.freshteam.com")
	// The search index serves a preview cut near 1000 characters, in the stored
	// HTML and without closing the tags it opened.
	assert.Less(t, len(first.Description.Or("")), 1001)
	assert.Contains(t, first.Description.Or(""), "<")

	reality, ok := first.Reality.Get()
	require.True(t, ok)
	// reality rides on every row; ghost is raised only when evidence fires, and
	// nothing in the live catalogue raises it today.
	assert.Equal(t, RealityClassStale, reality.Class.Or(""))
	assert.Equal(t, 27, reality.AgeDays.Or(-1))
	// openapi.yaml calls ghost nullable and says most postings carry null, but
	// the API omits the key outright.
	assert.True(t, first.Ghost.IsEmpty())

	second := res.Data[1]
	assert.Equal(t, "golang-developer-marktine-technology-solutions-pvt-ltd-3jnmgyef", second.PublicSlug)
	assert.Equal(t, "marktine-technology-solutions-pvt-ltd", second.CompanySlug.Or(""))
	assert.Equal(t, JobWorkModeRemote, second.WorkMode.Or(""))

	filt, err := c.SearchJobs(ctx, SearchJobsParams{CompanySlug: []string{MockCompanySlug}, Limit: NewOptInt(2)})
	require.NoError(t, err)
	fMeta, ok := filt.Meta.Get()
	require.True(t, ok)
	assert.Equal(t, 531, fMeta.Total.Or(0))
	require.Len(t, filt.Data, 2)
	assert.Equal(t, []string{"account-executive-enterprise-grower-israel-stripe-lvjix47f", "Stripe", "stripe", "greenhouse"},
		[]string{filt.Data[0].PublicSlug, filt.Data[0].Company, filt.Data[0].CompanySlug.Or(""), filt.Data[0].Source.Or("")})
	assert.Contains(t, jobURL(filt.Data[0]), "stripe.com/jobs")

	unk, err := c.SearchJobs(ctx, SearchJobsParams{CompanySlug: []string{MockUnknownCompanySlug}, Limit: NewOptInt(1)})
	require.NoError(t, err)
	uMeta, ok := unk.Meta.Get()
	require.True(t, ok)
	// A bad VALUE is silent: only a bad parameter NAME is reported.
	assert.Equal(t, 0, uMeta.Total.Or(-1))
	assert.Empty(t, unk.Data)
	assert.Empty(t, uMeta.IgnoredParams)

	// The singular "country" filters nothing, so the response is the whole
	// catalogue with a 200 and a full page of rows. The total is the unfiltered
	// catalogue, which is the whole problem.
	ign, err := c.SearchJobs(ctx, SearchJobsParams{Q: NewOptString(MockIgnoredParamsQuery), Limit: NewOptInt(1)})
	require.NoError(t, err)
	iMeta, ok := ign.Meta.Get()
	require.True(t, ok)
	require.Len(t, iMeta.IgnoredParams, 1)
	assert.Equal(t, "country", iMeta.IgnoredParams[0].Param)
	assert.Equal(t, "countries", iMeta.IgnoredParams[0].DidYouMean.Or(""))
	assert.Equal(t, 1476309, iMeta.Total.Or(0))
}

func TestFacetsCompaniesCitiesAndJob(t *testing.T) {
	c, ctx := newTestClient(t), t.Context()

	fac, err := c.GetJobFacets(ctx, GetJobFacetsParams{Q: NewOptString("golang")})
	require.NoError(t, err)
	assert.Equal(t, 2857, fac.Data.Total)
	assert.Len(t, fac.Data.Facets, 24)
	require.Contains(t, fac.Data.Facets, "work_mode")
	assert.Equal(t, 467, fac.Data.Facets["work_mode"]["remote"])
	require.Contains(t, fac.Data.Facets, "skills")
	assert.NotEmpty(t, fac.Data.Facets["skills"])
	// company_slug has no distribution; searchCompanies is its typeahead.
	assert.NotContains(t, fac.Data.Facets, "company_slug")
	stats, ok := fac.Data.Stats.Get()
	require.True(t, ok)
	// The continuous facets come back as ranges instead of counts.
	assert.Contains(t, stats, "salary_min")
	assert.Contains(t, stats, "experience_years_min")

	cs, err := c.SearchCompanies(ctx, SearchCompaniesParams{Q: NewOptString(MockCompanyQuery), Limit: NewOptInt(3)})
	require.NoError(t, err)
	cMeta, ok := cs.Meta.Get()
	require.True(t, ok)
	assert.Equal(t, 72, cMeta.Total.Or(0))
	require.Len(t, cs.Data, 3)
	assert.Equal(t, "adria-solutions", cs.Data[0].Slug)
	assert.Equal(t, "Adria Solutions", cs.Data[0].Name)
	assert.Equal(t, 67, cs.Data[0].JobCount.Or(0))
	// Two catalogue companies share this name, which is why resolving a name has
	// to return a list.
	assert.Equal(t, "adria-solutions-ltd", cs.Data[1].Slug)
	assert.Equal(t, 51, cs.Data[1].JobCount.Or(0))
	// v1.1.0 names every field CompanySummary serves, so nothing spills into
	// additionalProperties any more.
	assert.Empty(t, cs.Data[0].AdditionalProps)

	nm, err := c.SearchCompanies(ctx, SearchCompaniesParams{Q: NewOptString(MockNoMatchCompanyQuery)})
	require.NoError(t, err)
	nmMeta, ok := nm.Meta.Get()
	require.True(t, ok)
	assert.Equal(t, 0, nmMeta.Total.Or(-1))
	assert.Empty(t, nm.Data)

	// GetCompany covers the fields no other endpoint serves, the reason this
	// operation is wired at all.
	co, err := c.GetCompany(ctx, GetCompanyParams{Slug: MockCompanySlug, Limit: NewOptInt(1)})
	require.NoError(t, err)
	comp, ok := co.Data.Company.Get()
	require.True(t, ok)
	assert.Equal(t, []string{"stripe", "Stripe", "enterprise"}, []string{comp.Slug, comp.Name, comp.Maturity.Or("")})
	assert.Equal(t, 2012, comp.YearFounded.Or(0))
	assert.Contains(t, comp.Industries, "fintech")
	assert.Contains(t, comp.RemoteRegions, "eu")
	// openapi.yaml documents W21 as the yc_batch form, but the values the API
	// holds are written out in full, which is why this endpoint is the only way
	// to learn the vocabulary.
	assert.Equal(t, []string{"Summer 2009"}, comp.YcBatch)
	assert.Equal(t, []string{"Active"}, comp.YcStatus)
	assert.Contains(t, comp.YcFlags, "top_company")
	// Documented as always null on this unauthenticated schema.
	assert.Equal(t, 0, comp.MyVote.Or(-1))
	require.Len(t, co.Data.Jobs, 1)
	assert.Equal(t, "stripe", co.Data.Jobs[0].CompanySlug.Or(""))
	assert.False(t, co.Data.ReferralAvailable.Or(true))

	cities, err := c.SearchCities(ctx, SearchCitiesParams{Q: NewOptString(MockCityQuery), Country: NewOptString(MockCityCountry)})
	require.NoError(t, err)
	require.NotEmpty(t, cities.Data)
	assert.Equal(t, "London", cities.Data[0].Value)
	assert.Equal(t, "gb", cities.Data[0].Country)

	jRes, err := c.GetJob(ctx, GetJobParams{Slug: MockJobSlug})
	require.NoError(t, err)
	job := jRes.Data
	assert.Equal(t, []string{MockJobSlug, "Program Manager, Intake & Portfolio Management", "Stripe", "stripe"},
		[]string{job.PublicSlug, job.Title, job.Company, job.CompanySlug.Or("")})
	assert.Contains(t, jobURL(job), "gh_jid=7569678")
	// Unlike the search preview, detail is the whole stored body.
	assert.Greater(t, len(job.Description.Or("")), 1000)
	assert.Contains(t, job.Description.Or(""), "<p>")

	_, err = c.GetJob(ctx, GetJobParams{Slug: MockUnknownJobSlug})
	var sc *ErrorStatusCode
	require.ErrorAs(t, err, &sc)
	assert.Equal(t, 404, sc.StatusCode)
	assert.Equal(t, "not found", sc.Response.Error)
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransport(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { gotUA = r.Header.Get("User-Agent") }))
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := (&http.Client{Transport: Transport{}}).Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	assert.Equal(t, DefaultUserAgent, gotUA)
	// RoundTrip clones before setting the header because the RoundTripper
	// contract forbids touching the request the caller still holds.
	assert.Empty(t, req.Header.Get("User-Agent"))

	var captured *http.Request
	req2, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://freehire.me/api/v1/jobs/search", nil)
	require.NoError(t, err)
	_, err = Transport{Base: rtFunc(func(r *http.Request) (*http.Response, error) {
		captured = r
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})}.RoundTrip(req2)
	require.NoError(t, err)
	require.NotNil(t, captured)
	assert.Equal(t, DefaultUserAgent, captured.Header.Get("User-Agent"))
	assert.NotSame(t, req2, captured)
}
