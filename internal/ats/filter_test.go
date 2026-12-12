package ats

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dj(id, title, orgUnit, desc, loc string, posted time.Time, fields map[string][]string, remote bool) dumpJob {
	return dumpJob{
		summary: JobSummary{JobID: id, Title: title, Location: loc, PostedAt: posted.Format("2006-01-02"), URL: "https://example.com/" + id},
		sortKey: posted, orgUnit: orgUnit, description: desc, locations: loc, fields: fields, isRemote: remote,
	}
}

func testJobs() []dumpJob {
	day := func(n int) time.Time { return time.Date(2026, 7, n, 0, 0, 0, 0, time.UTC) }
	return []dumpJob{
		dj(
			"a",
			"Senior Go Engineer",
			"Platform",
			"You will write Go services",
			"Taipei, Taiwan",
			day(1),
			map[string][]string{"team": {"Platform"}, "commitment": {"Full-time"}},
			false,
		),
		dj(
			"b",
			"Frontend Engineer",
			"Web",
			"React and TypeScript, some Go tooling",
			"London, UK",
			day(3),
			map[string][]string{"team": {"Web"}, "commitment": {"Full-time"}},
			false,
		),
		dj(
			"c",
			"Data Scientist",
			"ML",
			"Python and statistics",
			"Remote - US",
			day(2),
			map[string][]string{"team": {"ML"}, "commitment": {"Contract"}},
			true,
		),
	}
}

func TestSearchDumpQueriesAndFilters(t *testing.T) {
	for _, tc := range []struct {
		p       SearchParams
		wantIDs []string
	}{
		{SearchParams{}, []string{"b", "c", "a"}},
		{SearchParams{Query: "go engineer"}, []string{"a", "b"}},
		{SearchParams{Location: "taipei"}, []string{"a"}},
		{SearchParams{Location: "remote"}, []string{"c"}},
		{SearchParams{Filters: FilterSet{"team": {"Platform", "Web"}, "commitment": {"Full-time"}}}, []string{"b", "a"}},
		{SearchParams{Filters: FilterSet{"team": {"platform"}}}, []string{"a"}},
		{SearchParams{Page: math.MaxInt}, []string{}},
	} {
		res, err := searchDump(testJobs(), tc.p)
		require.NoError(t, err)
		assert.Equal(t, tc.wantIDs, jobIDs(res.Jobs), tc.p)
	}

	_, err := searchDump(testJobs(), SearchParams{Filters: FilterSet{"bogus": {"x"}}})
	require.ErrorContains(t, err, "team")

	// Org-unit ranks before description; ID tiebreak when rank and time tie.
	older := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	res, err := searchDump([]dumpJob{
		dj("org", "Engineer", "Platform", "", "Remote", older, nil, true),
		dj("body", "Engineer", "", "Build the platform", "Remote", older.Add(24*time.Hour), nil, true),
	}, SearchParams{Query: "platform"})
	require.NoError(t, err)
	assert.Equal(t, []string{"org", "body"}, jobIDs(res.Jobs))

	res, err = searchDump([]dumpJob{
		dj("b", "Engineer", "", "", "Remote", older, nil, true),
		dj("a", "Engineer", "", "", "Remote", older, nil, true),
	}, SearchParams{})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, jobIDs(res.Jobs))

	// Multi-valued field matching + distinctFilters.
	multi := []dumpJob{
		dj("m", "Engineer", "", "", "X", older, map[string][]string{"department": {"Engineering", "Platform"}}, false),
		dj("n", "Designer", "", "", "X", older, map[string][]string{"department": {"Design"}}, false),
	}
	res, err = searchDump(multi, SearchParams{Filters: FilterSet{"department": {"platform"}}})
	require.NoError(t, err)
	assert.Equal(t, []string{"m"}, jobIDs(res.Jobs))
	assert.Equal(t, []string{"Design", "Engineering", "Platform"}, distinctFilters(multi)["department"])

	fs := distinctFilters(testJobs())
	assert.Equal(t, []string{"ML", "Platform", "Web"}, fs["team"])
	assert.Len(t, fs["commitment"], 2)
}

func TestSearchDumpPagination(t *testing.T) {
	jobs := make([]dumpJob, 45)
	for i := range jobs {
		posted := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Hour)
		jobs[i] = dj(strings.Repeat("z", 3)+string(rune('a'+i%26))+string(rune('0'+i/26)), "Engineer", "", "", "X", posted, nil, false)
	}
	p2, err := searchDump(jobs, SearchParams{Page: 2})
	require.NoError(t, err)
	assert.Equal(t, 45, p2.TotalCount)
	assert.Equal(t, 3, p2.TotalPages)
	assert.Len(t, p2.Jobs, pageSize)

	p3, err := searchDump(jobs, SearchParams{Page: 3})
	require.NoError(t, err)
	assert.Len(t, p3.Jobs, 5)

	p9, err := searchDump(jobs, SearchParams{Page: 9})
	require.NoError(t, err)
	assert.Empty(t, p9.Jobs)

	// Determinism: two identical calls agree item-for-item.
	again, err := searchDump(jobs, SearchParams{Page: 2})
	require.NoError(t, err)
	assert.Equal(t, jobIDs(p2.Jobs), jobIDs(again.Jobs))
}
