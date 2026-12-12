package ats

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/hrmos"
)

func TestHrmosContract(t *testing.T) {
	srv := hrmos.NewMockServer()
	t.Cleanup(srv.Close)
	a := NewHrmosAdapter(srv.URL, testHTTP, nil)

	runAdapterContract(t, adapterContract{
		name: "hrmos", adapter: a, rosterLen: len(hrmos.Companies),
		parseURLs: []urlCase{
			{"https://hrmos.co/pages/moneyforward", "moneyforward"},
			{"https://hrmos.co/pages/moneyforward/jobs", "moneyforward"},
			{"https://hrmos.co/pages/moneyforward/jobs/0000265", "moneyforward"},
			{"https://example.com/pages/moneyforward/jobs", ""},
		},
		slug: hrmos.MockSlugPaged, searchTotal: 203, detailNotFoundID: hrmos.MockJobIDNotFound,
	})

	for _, slug := range []string{hrmos.MockSlugPaged, hrmos.MockSlugSmall} {
		fs := mustFilters(t, a, slug)
		require.NotEmpty(t, fs)
		for key, values := range fs {
			for _, v := range values {
				assert.Greater(t, mustSearch(t, a, slug, SearchParams{Filters: FilterSet{key: {v}}}).TotalCount, 0)
			}
		}
	}
	assertSearchErr(
		t,
		a,
		hrmos.MockSlugPaged,
		SearchParams{Filters: FilterSet{"no-such-key": {"x"}}},
		`unknown filter key "no-such-key"; valid keys:`,
	)
	assert.Equal(t, 86, mustSearch(t, a, hrmos.MockSlugNoFacets, SearchParams{}).TotalCount)
	assert.Empty(t, mustFilters(t, a, hrmos.MockSlugNoFacets))

	for _, j := range mustSearch(t, a, hrmos.MockSlugSmall, SearchParams{}).Jobs {
		if j.JobID == hrmos.MockJobIDSalary {
			assert.Contains(t, j.Location, "［渋谷本社］")
		}
	}
	d := mustDetail(t, a, hrmos.MockSlugSmall, hrmos.MockJobIDSalary)
	assert.Equal(t, hrmos.MockJobIDSalary, d.JobID)
	assert.NotEmpty(t, d.Description)

	dShin := mustDetail(t, a, hrmos.MockSlugShinsotsu, hrmos.MockJobIDShinsotsu)
	assertJobDetail(
		t,
		JobDetail{
			Company:  "ラクスル株式会社",
			PostedAt: "2026-01-08",
			Location: "東京都港区麻布台一丁目3番1号 麻布台ヒルズ 森JPタワー 19階",
		},
		*dShin,
	)
	assert.NotEqual(t, dShin.Title, dShin.Company)

	for _, j := range mustSearch(t, a, hrmos.MockSlugPaged, SearchParams{}).Jobs {
		if j.JobID == "00000des01" {
			assert.Equal(t, "東京都港区芝浦3-1-21 msb Tamachi 田町ステーションタワーS 21F 他(3)", j.Location)
		}
	}
	assert.Equal(t, 0, mustSearch(t, a, hrmos.MockSlugPaged, SearchParams{Location: "remote"}).TotalCount)
	assert.Greater(t, mustSearch(t, a, hrmos.MockSlugSmall, SearchParams{Location: "渋谷"}).TotalCount, 0)

	dump, err := hrmos.NewClient(srv.URL, testHTTP).AllJobs(t.Context(), hrmos.MockSlugPaged)
	require.NoError(t, err)
	want := map[string]bool{}
	for _, j := range dump.Jobs {
		if slices.Contains(j.Chips, "エンジニア") {
			want[j.ID] = true
		}
	}
	allEng := allSearchJobs(t, a, hrmos.MockSlugPaged, SearchParams{Filters: FilterSet{"職種": {"エンジニア"}}})
	assert.Len(t, allEng, len(want))
	for _, j := range allEng {
		assert.True(t, want[j.JobID])
	}

	for _, tc := range []struct {
		loc  string
		want bool
	}{
		{
			"東京都港区芝浦3-1-21",
			false,
		}, {"フルリモート", true}, {"リモート勤務可", true}, {"在宅勤務", true}, {"フルテレワーク", true}, {"Remote (Japan)", true},
	} {
		assert.Equal(t, tc.want, hrmosIsRemote(tc.loc))
	}
	assert.Equal(t, "2021-06-02", hrmosPostedAt("2021-06-02T13:25:56.000Z"))
	assert.Equal(t, "", hrmosPostedAt(""))
}
