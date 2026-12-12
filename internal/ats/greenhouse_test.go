package ats

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/greenhouse"
)

func TestGreenhouseContract(t *testing.T) {
	srv := greenhouse.NewMockServer()
	t.Cleanup(srv.Close)
	a, err := NewGreenhouseAdapter(srv.URL, testHTTP, nil)
	require.NoError(t, err)

	const board = "safariai"
	runAdapterContract(t, adapterContract{
		name: "greenhouse", adapter: a, rosterLen: len(greenhouse.Companies), slug: board,
		searchTotal: 5, searchCheckAll: true, searchCheckDate: true,
		firstJob: &JobSummary{JobID: "6100001004"}, filterKeys: []string{"department", "office"}, unknownSlug: "doesnotexist",
	})

	assert.Empty(t, mustSearch(t, a, board, SearchParams{Page: 2}).Jobs)
	assert.Equal(t, []string{"Data", "Design", "Engineering", "People", "Platform"}, mustFilters(t, a, board)["department"])

	for _, tc := range []struct {
		p         SearchParams
		wantCnt   int
		wantID    string
		wantTitle string
	}{
		{SearchParams{Query: "agent platform"}, 2, "6100001002", ""},
		{SearchParams{Query: "kubernetes"}, 1, "", "Senior Backend Engineer"},
		{SearchParams{Query: "people"}, 1, "", "Technical Recruiter"},
		{SearchParams{Location: "remote"}, 1, "", "Product Designer"},
		{SearchParams{Location: "london"}, 1, "", "Data Scientist"},
		{SearchParams{Filters: FilterSet{"department": {"Engineering"}}}, 2, "", ""},
		{SearchParams{Filters: FilterSet{"department": {"Platform"}}}, 1, "6100001001", ""},
	} {
		res := mustSearch(t, a, board, tc.p)
		assert.Equal(t, tc.wantCnt, res.TotalCount)
		assertJobSummary(t, JobSummary{JobID: tc.wantID, Title: tc.wantTitle}, res.Jobs[0])
	}

	d := mustDetail(t, a, "anthropic", "4461450008")
	assert.True(t, strings.HasPrefix(d.Title, "Account Executive"))
	assert.Equal(t, "Anthropic", d.Company)
	assert.Contains(t, d.Description, "About Anthropic")
	assert.NotContains(t, d.Description, "&lt;")
	assert.NotContains(t, d.Description, "<div")
	assert.Equal(t, greenhouse.MockNonRosterBoard, mustDetail(t, a, greenhouse.MockNonRosterBoard, "4461450008").Company)
	assertDetailErr(t, a, "anthropic", "not-a-number", "")
	assertDetailErr(t, a, "anthropic", "999999999999", "")
}
