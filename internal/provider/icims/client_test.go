package icims

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testClient(t *testing.T, suffix string) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	return NewClient(srv.URL+suffix, srv.Client())
}

func customClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client())
}

func TestSearchCases(t *testing.T) {
	c := testClient(t, "")
	for _, tc := range []struct {
		name  string
		req   SearchRequest
		check func(*testing.T, *SearchResponse)
	}{
		{"all", SearchRequest{}, func(t *testing.T, got *SearchResponse) {
			assert.Equal(t, [3]int{1, 3, 3}, [3]int{got.TotalPages, len(got.Jobs), got.PageSize})
			assert.Equal(t,
				[3]string{"1977", "Senior Product Manager", "senior-product-manager"},
				[3]string{got.Jobs[0].ID, got.Jobs[0].Title, got.Jobs[0].Slug})
			assert.Contains(t, got.Jobs[0].Location, "Austin")
		}},
		{"filtered", SearchRequest{Keyword: "Product"}, func(t *testing.T, got *SearchResponse) {
			assert.NotEmpty(t, got.Jobs)
			assert.LessOrEqual(t, len(got.Jobs), 3)
		}},
		// Free text must resolve to the encoded option value; the mock only
		// returns the Austin fixture when searchLocation contains "Austin".
		{"location free text", SearchRequest{Locations: []string{"Austin"}}, func(t *testing.T, got *SearchResponse) {
			require.Len(t, got.Jobs, 2)
			for _, j := range got.Jobs {
				assert.Contains(t, j.Location, "Austin")
				assert.NotContains(t, j.Location, "Lorton")
			}
			assert.Equal(t, []string{"1977", "1922"}, []string{got.Jobs[0].ID, got.Jobs[1].ID})
		}},
		{"location encoded", SearchRequest{Locations: []string{"12781-12827-Austin"}}, func(t *testing.T, got *SearchResponse) {
			require.Len(t, got.Jobs, 2)
			assert.Equal(t, "1977", got.Jobs[0].ID)
		}},
		{"location unknown", SearchRequest{Locations: []string{"Seattle"}}, func(t *testing.T, got *SearchResponse) {
			assert.Equal(t, [2]int{0, 0}, [2]int{len(got.Jobs), got.PageSize})
		}},
		// "US" matches the Austin and Lorton options; both encoded values ride
		// one query as repeated searchLocation params and the server unions them
		// in the board's native order.
		{"location multi match OR", SearchRequest{Locations: []string{"US"}}, func(t *testing.T, got *SearchResponse) {
			require.Len(t, got.Jobs, 3)
			assert.Equal(t, []string{"1977", "1925", "1922"}, []string{got.Jobs[0].ID, got.Jobs[1].ID, got.Jobs[2].ID})
		}},
		{"no results", SearchRequest{Keyword: "zzzznonexistentkeyword12345"}, func(t *testing.T, got *SearchResponse) {
			assert.Equal(t, [2]int{0, 1}, [2]int{len(got.Jobs), got.TotalPages})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.Search(t.Context(), &tc.req)
			require.NoError(t, err)
			tc.check(t, got)
		})
	}
	_, err := testClient(t, "/unknown").Search(t.Context(), &SearchRequest{})
	require.ErrorIs(t, err, ErrCompanyNotFound)
}

// Some tenants expose a country token in option labels while job cards
// only show city/state. Filtering unfiltered cards by the original "US"
// text would therefore drop both valid jobs; encoded option values must
// remain the source of truth, sent together in a single request. A broad
// term matching many options must not fan out into per-location requests.
func TestSearchLocationCustomServers(t *testing.T) {
	var reqs atomic.Int32
	var lastLocs []string
	c1 := customClient(t, func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		lastLocs = r.URL.Query()["searchLocation"]
		var jobs []string
		if len(lastLocs) == 0 || slices.Contains(lastLocs, "1-1-Austin") {
			jobs = append(jobs, jobCardHTML("1", "Austin role", "Austin, TX"))
		}
		if len(lastLocs) == 0 || slices.Contains(lastLocs, "1-2-Lorton") {
			jobs = append(jobs, jobCardHTML("2", "Lorton role", "Lorton, VA"))
		}
		writeSearchHTML(w, []string{`<option value="1-1-Austin">TX Austin US</option>`, `<option value="1-2-Lorton">VA Lorton US</option>`}, jobs, 1)
	})
	got, err := c1.Search(t.Context(), &SearchRequest{Locations: []string{"US"}})
	require.NoError(t, err)
	require.Len(t, got.Jobs, 2)
	assert.Equal(t, []string{"1", "2"}, []string{got.Jobs[0].ID, got.Jobs[1].ID})
	assert.Equal(t, []string{"1-1-Austin", "1-2-Lorton"}, lastLocs)
	assert.Equal(t, int32(2), reqs.Load())

	reqs.Store(0)
	c2 := customClient(t, func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		lastLocs = r.URL.Query()["searchLocation"]
		opts := make([]string, 14)
		for i := range opts {
			opts[i] = fmt.Sprintf(`<option value="1-%d-City%d">CA City%d US</option>`, i, i, i)
		}
		writeSearchHTML(w, opts, []string{jobCardHTML("1", "Role", "City0, CA")}, 1)
	})
	got, err = c2.Search(t.Context(), &SearchRequest{Locations: []string{"CA"}})
	require.NoError(t, err)
	assert.Len(t, got.Jobs, 1)
	assert.Len(t, lastLocs, 14)
	assert.Equal(t, int32(2), reqs.Load())

	var gotCats, gotTypes []string
	c3 := customClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotCats, gotTypes = r.URL.Query()["searchCategory"], r.URL.Query()["searchPositionType"]
		writeSearchHTML(w, nil, []string{jobCardHTML("1", "T", "L")}, 1)
	})
	_, err = c3.Search(t.Context(), &SearchRequest{Categories: []string{"100", "200"}, PositionTypes: []string{"2049"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"100", "200"}, gotCats)
	assert.Equal(t, []string{"2049"}, gotTypes)
}

func TestJobDetailCases(t *testing.T) {
	c := testClient(t, "")
	got, err := c.JobDetail(t.Context(), "1977")
	require.NoError(t, err)
	assert.Equal(t, [3]string{"1977", "Senior Product Manager", "FULL_TIME"}, [3]string{got.ID, got.Title, got.EmploymentType})
	assert.Contains(t, got.Location, "Austin")
	assert.NotEmpty(t, got.DescriptionHTML)
	assert.NotEmpty(t, got.PostedAtRaw)

	_, err = c.JobDetail(t.Context(), "999999999")
	require.ErrorIs(t, err, ErrJobNotFound)
	_, err = NewClient("https://example.icims.com", http.DefaultClient).JobDetail(t.Context(), "abc")
	require.ErrorContains(t, err, "numeric")
	assert.Equal(t, "https://careers-buspatrol.icims.com/jobs/1977/job/job", JobURL("careers-buspatrol.icims.com", "1977"))

	for _, tc := range []struct {
		handler http.HandlerFunc
		wantMsg string
	}{
		{func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, ""},
		{func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><title>Maintenance</title><body>Try again later</body></html>`))
		}, "unrecognized detail page"},
	} {
		_, err := customClient(t, tc.handler).JobDetail(t.Context(), "1")
		require.Error(t, err)
		if tc.wantMsg != "" {
			assert.ErrorContains(t, err, tc.wantMsg)
		}
		assert.NotErrorIs(t, err, ErrJobNotFound)
	}
}

func jobCardHTML(id, title, location string) string {
	return fmt.Sprintf(`<li class="iCIMS_JobCardItem"><span class="sr-only field-label">Location</span><span>%s</span><a class="iCIMS_Anchor" href="/jobs/%s/job-title/job"><h3>%s</h3></a></li>`, location, id, title)
}

func writeSearchHTML(w http.ResponseWriter, options, jobs []string, totalPages int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><body><form id="searchForm"><input name="searchKeyword"/><select name="searchLocation">%s</select></form><div class="iCIMS_PagingBatch">Page 1 of %d</div><ul class="iCIMS_JobsTable">%s</ul></body></html>`, strings.Join(options, ""), totalPages, strings.Join(jobs, ""))
}
