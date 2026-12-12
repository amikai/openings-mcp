package ats

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/rippling"
)

func TestRipplingContract(t *testing.T) {
	srv := rippling.NewMockServer()
	t.Cleanup(srv.Close)
	a, err := NewRipplingAdapter(srv.URL, testHTTP, nil)
	require.NoError(t, err)

	const board = "pythian"
	runAdapterContract(t, adapterContract{
		name: "rippling", adapter: a, rosterLen: len(rippling.Companies),
		parseURLs: []urlCase{
			{"https://ats.rippling.com/pythian/jobs", "pythian"},
			{"https://ats.rippling.com/boom-supersonic/jobs/144f", "boom-supersonic"},
			{"https://ATS.rippling.com/Pythian", "pythian"}, {"https://jobs.example.com/pythian", ""},
		},
		slug: board, searchTotal: 12, searchCheckAll: true, query: "engineer", queryTotal: 5, location: "remote", locationTotal: 2,
		detailID: "144f31c4-38a4-4666-97b4-2c88a3f123da", detailNoHTML: true, detailContains: []string{"Pythian", "DevOps"},
		detail: &JobDetail{
			JobID:    "144f31c4-38a4-4666-97b4-2c88a3f123da",
			Title:    "DevOps Engineer",
			Company:  "Pythian",
			Location: "India; United Kingdom; Poland; Spain; Romania",
			PostedAt: "2026-06-25",
		},
		detailNotFoundID: "1b2c3d4e-5f60-4789-8abc-def012345678", unknownSlug: "this-board-does-not-exist-xyz",
	})

	byID := map[string]JobSummary{}
	for _, j := range mustSearch(t, a, board, SearchParams{}).Jobs {
		assert.NotContains(t, byID, j.JobID)
		byID[j.JobID] = j
	}
	assert.Equal(t, "Poland; Spain; Romania; India; United Kingdom", byID["144f31c4-38a4-4666-97b4-2c88a3f123da"].Location)
	assert.Empty(t, mustSearch(t, a, board, SearchParams{Page: 2}).Jobs)
	assert.Equal(t, []string{"Managed Services", "Sales"}, mustFilters(t, a, board)["department"])

	for _, tc := range []struct {
		p    SearchParams
		want int
	}{
		{
			SearchParams{Query: "managed services"},
			10,
		}, {SearchParams{Location: "canada"}, 2}, {SearchParams{Filters: FilterSet{"department": {"Sales"}}}, 2},
	} {
		assert.Equal(t, tc.want, mustSearch(t, a, board, tc.p).TotalCount)
	}
	for _, j := range mustSearch(t, a, board, SearchParams{Query: "engineer"}).Jobs {
		assert.Contains(t, strings.ToLower(j.Title), "engineer")
	}
	assert.Equal(t, "Pythian", mustDetail(t, a, rippling.MockNonRosterBoard, "144f31c4-38a4-4666-97b4-2c88a3f123da").Company)
}
