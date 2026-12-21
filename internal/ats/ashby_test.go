package ats

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/ashby"
)

func TestAshbyContract(t *testing.T) {
	srv := ashby.NewMockServer()
	t.Cleanup(srv.Close)
	a, err := NewAshbyAdapter(srv.URL, testHTTP, nil)
	require.NoError(t, err)

	runAdapterContract(t, adapterContract{
		name: "ashby", adapter: a, rosterLen: len(ashby.Companies), slug: ashby.MockBoardName,
		searchTotal: 5, searchCheckAll: true, query: "agent platform", queryFirstTitle: "Software Engineer (Agent Platform)",
		filterKeys: []string{"department", "employmentType", "workplaceType"},
		detailID:   "7724fbe3-6a27-4418-9705-2dcc40751a16", detail: &JobDetail{Title: "Software Engineer (Agent Platform)"},
		detailNotFoundID: "no-such-id", unknownSlug: "not-in-mock",
	})

	assert.NotEmpty(t, mustSearch(t, a, ashby.MockBoardName, SearchParams{Filters: FilterSet{"employmentType": {"FullTime"}}}).Jobs)
	r1, r2 := mustSearch(t, a, ashby.MockBoardName, SearchParams{}), mustSearch(t, a, ashby.MockBoardName, SearchParams{})
	assert.Equal(t, jobIDs(r1.Jobs), jobIDs(r2.Jobs))
	assert.True(t, strings.HasPrefix(r1.Jobs[0].PostedAt, "20"))
	assert.Equal(t, ashby.MockNonRosterBoard, mustDetail(t, a, ashby.MockNonRosterBoard, "7724fbe3-6a27-4418-9705-2dcc40751a16").Company)

	assert.Empty(t, ashbyPostedAt(ashby.NilDateTime{Null: true}))
	assert.Equal(t, "2026-05-01", ashbyPostedAt(ashby.NewNilDateTime(time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC))))

	var hits atomic.Int32
	// Wrap the mock with a counter via a reverse proxy style: use custom
	// RoundTripper counting requests to the mock.
	base := srv.Client().Transport
	if base == nil {
		base = http.DefaultTransport
	}
	hc := &http.Client{Timeout: 5 * time.Second, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return base.RoundTrip(r)
	})}
	cached, err := NewAshbyAdapter(srv.URL, hc, NewDumpCache(DumpCacheConfig{TTL: time.Hour}))
	require.NoError(t, err)
	mustFilters(t, cached, ashby.MockBoardName)
	res := mustSearch(t, cached, ashby.MockBoardName, SearchParams{})
	mustDetail(t, cached, ashby.MockBoardName, res.Jobs[0].JobID)
	assert.Equal(t, int32(1), hits.Load())
}
