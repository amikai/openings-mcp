package asus

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cultureCookie is a transport that carries the culture cookie
// /Home/SetLanguage?culture=<culture> would set on a real session.
type cultureCookie string

func (c cultureCookie) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Cookie", "hrisweb.test=c="+string(c)+"|uic="+string(c))
	return http.DefaultTransport.RoundTrip(req)
}

func TestAsus(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, ctx := NewClient(srv.URL, srv.Client()), t.Context()

	for _, tc := range []struct {
		req            *SearchRequest
		wantErr, empty bool
	}{
		{nil, false, false},
		{&SearchRequest{Keyword: "AI", Categories: []string{"研究發展"}, Location: "TW"}, false, false},
		{&SearchRequest{Keyword: "xyz999foobar"}, false, true},
		{&SearchRequest{Page: -1}, true, false},
	} {
		rsp, err := c.Search(ctx, tc.req)
		if tc.wantErr {
			require.Error(t, err)
		} else if require.NoError(t, err); tc.empty {
			assert.Empty(t, rsp.Jobs)
		} else {
			require.NotEmpty(t, rsp.Jobs)
			assert.Positive(t, rsp.TotalPages)
			if tc.req == nil {
				require.Len(t, rsp.Categories, 4)
				assert.Equal(t, "研究發展", rsp.Categories[0].Value)
				assert.NotEmpty(t, rsp.Countries)
				assert.NotEmpty(t, rsp.Experiences)
			}
		}
	}

	// A search carries back the filter options of whichever locale the session
	// is in, rather than a set this package froze in one language.
	enRsp, err := NewClient(srv.URL, &http.Client{Transport: cultureCookie("en-US")}).Search(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, "Research and Development", enRsp.Categories[0].Value)

	detail, err := c.Detail(ctx, "762c08de-1daa-4aa8-9668-d8a746ce24a8")
	require.NoError(t, err)
	assert.Equal(t, "762c08de-1daa-4aa8-9668-d8a746ce24a8", detail.ID)
	_, err = c.Detail(ctx, "invalid-sn")
	require.Error(t, err)

	cities, err := c.GetCities(ctx, "TW")
	require.NoError(t, err)
	require.NotEmpty(t, cities)
	assert.Equal(t, "TPE", cities[0].Value)

	base := "https://recruit.asus.com"
	doc := func(name string) *goquery.Document {
		d, err := goquery.NewDocumentFromReader(bytes.NewReader(td(name)))
		require.NoError(t, err)
		return d
	}
	vals := func(opts []FilterOption) (out []string) {
		for _, o := range opts {
			out = append(out, o.Value)
		}
		return out
	}

	rsp := parseSearchDoc(doc("jobs_rsp.html"), base)
	require.NotEmpty(t, rsp.Jobs)
	assert.Positive(t, rsp.TotalPages)
	assert.Equal(t, 1, rsp.CurrentPage)
	assert.NotEmpty(t, rsp.Jobs[0].Title)
	assert.NotEmpty(t, rsp.Jobs[0].ID)
	assert.Contains(t, rsp.Jobs[0].DetailURL, base)
	assert.Equal(t, []string{"研究發展", "業務/行銷", "工程技術", "管理/支援"}, vals(rsp.Categories))
	assert.Equal(t, []string{"0", "1", "2", "3", "4"}, vals(rsp.Experiences))
	assert.Equal(t, "2年以下", rsp.Experiences[0].Label)
	countries := vals(rsp.Countries)
	// The "請選擇" placeholder carries no value and must not become an option.
	assert.NotContains(t, countries, "")
	assert.Contains(t, countries, "TW")
	// Slovenia deviates from ISO 3166-1 alpha-2 (SI).
	assert.Contains(t, countries, "SL")

	en := parseSearchDoc(doc("jobs_en_rsp.html"), base)
	// The same board serves a different set of category filter values to an
	// en-US session, which is why the options are read off the page rather than
	// compiled into the package.
	assert.Equal(t, []string{
		"Research and Development",
		"Marketing / Sales",
		"Technology / Engineering",
		"Business Support / Administration",
	}, vals(en.Categories))
	// Country and experience values stay locale-independent codes; only their
	// labels translate.
	assert.Equal(t, []string{"0", "1", "2", "3", "4"}, vals(en.Experiences))
	assert.Equal(t, "Less than 2 Years", en.Experiences[0].Label)
	assert.NotEmpty(t, parseSearchDoc(doc("jobs_filtered_rsp.html"), base).Jobs)

	// A zero-result page still renders the search form, so callers can offer the
	// filter options that would widen the search.
	empty := parseSearchDoc(doc("jobs_empty_rsp.html"), base)
	assert.Empty(t, empty.Jobs)
	assert.Zero(t, empty.TotalPages)
	assert.Zero(t, empty.CurrentPage)
	assert.NotEmpty(t, empty.Categories)

	d, err := parseDetailDoc(doc("job_detail_rsp.html"), "762c08de-1daa-4aa8-9668-d8a746ce24a8", base)
	require.NoError(t, err)
	assert.Equal(t, "762c08de-1daa-4aa8-9668-d8a746ce24a8", d.ID)
	for _, s := range []string{d.Title, d.Category, d.Location, d.Education, d.Description, d.Requirements} {
		assert.NotEmpty(t, s)
	}
	_, err = parseDetailDoc(doc("job_not_found_rsp.html"), "invalid-id", base)
	require.Error(t, err)
}
