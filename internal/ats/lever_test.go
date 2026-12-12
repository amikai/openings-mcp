package ats

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/lever"
)

func TestLeverContract(t *testing.T) {
	srv := lever.NewMockServer()
	t.Cleanup(srv.Close)
	a, err := NewLeverAdapter(srv.URL, testHTTP, nil)
	require.NoError(t, err)

	runAdapterContract(t, adapterContract{
		name: "lever", adapter: a, rosterLen: len(lever.Companies), slug: "leverdemo",
		searchTotal: 3, searchJobsLen: 3, searchCheckAll: true, searchCheckDate: true,
		query: "AbelsonTaylor", queryFirstTitle: "AbelsonTaylor Writer",
		filterContains: map[string][]string{"team": {"Professional Services"}, "department": {"Sales"}},
		detailID:       "33538a2f-d27d-4a96-8f05-fa4b0e4d940e", detail: &JobDetail{Title: "AbelsonTaylor Writer"},
		detailContains: []string{"Welcome to the Demo"}, detailNotFoundID: lever.MockNotFoundPostingID,
	})

	for _, tc := range []struct {
		p         SearchParams
		wantCnt   int
		wantTitle string
	}{
		{SearchParams{Query: "strikethrough"}, 1, "AbelsonTaylor Writer"},
		{SearchParams{Query: "never find a job better"}, 1, "AbelsonTaylor Writer"},
		{SearchParams{Filters: FilterSet{"team": {"Professional Services"}}}, 0, ""},
		{SearchParams{Filters: FilterSet{"department": {"Sales"}}}, 2, ""},
	} {
		res := mustSearch(t, a, "leverdemo", tc.p)
		require.NotEmpty(t, res.Jobs)
		if tc.wantCnt > 0 {
			assert.Equal(t, tc.wantCnt, res.TotalCount)
		}
		assertJobSummary(t, JobSummary{Title: tc.wantTitle}, res.Jobs[0])
	}

	assert.NotContains(t, mustDetail(t, a, "leverdemo", "33538a2f-d27d-4a96-8f05-fa4b0e4d940e").Description, "<")
	jobID := mustSearch(t, a, "somestartup", SearchParams{}).Jobs[0].JobID
	assert.Equal(t, "somestartup", mustDetail(t, a, "somestartup", jobID).Company)

	assert.Empty(t, leverPostedAt(&lever.Posting{CreatedAt: lever.OptNilInt64{Set: true, Null: true}}))
	assert.Equal(
		t,
		"2026-05-01",
		leverPostedAt(&lever.Posting{CreatedAt: lever.NewOptNilInt64(time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC).UnixMilli())}),
	)
}
