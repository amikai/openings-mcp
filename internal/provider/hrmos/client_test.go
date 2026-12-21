package hrmos

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client())
}

func TestAllJobs(t *testing.T) {
	c := newTestClient(t)

	got, err := c.AllJobs(t.Context(), MockSlugPaged)
	require.NoError(t, err)
	assert.Equal(t, 203, got.Total)
	require.Len(t, got.Jobs, 203)
	seen := make(map[string]bool, len(got.Jobs))
	for _, j := range got.Jobs {
		require.NotEmpty(t, j.ID)
		require.False(t, seen[j.ID], "duplicate job id %q", j.ID)
		seen[j.ID] = true
	}
	require.Len(t, got.Facets, 5)
	labels := make([]string, len(got.Facets))
	for i, f := range got.Facets {
		labels[i] = f.Label
		assert.NotContains(t, f.Options, "マーケティングアシスタント")
	}
	assert.Equal(t, []string{"雇用形態", "職種", "勤務地", "求人言語（Language）", "職種（詳細）"}, labels)
	assert.True(t, slices.Contains(got.Facets[1].Options, "プロダクトマネージャー"))
	assert.True(t, slices.Contains(got.Facets[4].Options, "プロダクトマネージャー"))

	for _, tc := range []struct {
		slug      string
		total     int
		numFacets int
	}{
		{MockSlugNoFacets, 86, 0},
		{MockSlugSmall, 9, 2},
	} {
		resp, err := c.AllJobs(t.Context(), tc.slug)
		require.NoError(t, err)
		assert.Equal(t, [3]int{tc.total, tc.total, tc.numFacets}, [3]int{resp.Total, len(resp.Jobs), len(resp.Facets)})
	}

	_, err = c.Jobs(t.Context(), MockSlugNotFound, 1)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestJobDetail(t *testing.T) {
	c := newTestClient(t)

	gotSal, err := c.JobDetail(t.Context(), MockSlugSmall, MockJobIDSalary)
	require.NoError(t, err)
	assert.Equal(t,
		[4]string{"JPY", "6000000", "10000000", "YEAR"},
		[4]string{gotSal.SalaryCurrency, gotSal.SalaryMin, gotSal.SalaryMax, gotSal.SalaryUnit},
	)

	gotNil, err := c.JobDetail(t.Context(), MockSlugPaged, MockJobID)
	require.NoError(t, err)
	assert.Equal(t, [4]string{}, [4]string{gotNil.SalaryCurrency, gotNil.SalaryMin, gotNil.SalaryMax, gotNil.SalaryUnit})

	// New-graduate (新卒) postings render without the JobPosting JSON-LD, so the
	// parser must fall back to the surrounding markup instead of failing.
	gotS, err := c.JobDetail(t.Context(), MockSlugShinsotsu, MockJobIDShinsotsu)
	require.NoError(t, err)
	assert.Equal(t, "【28新卒/内定直結3days】巨大産業を変革し続ける“ラクスル流”事業開発", gotS.Title)
	// 新卒 is its own employment type on this surface, not 正社員.
	assert.Equal(t, [4]string{"ラクスル株式会社", "https://recruit.raksul.com/", "2026-01-08T12:11:37.000Z", "新卒"},
		[4]string{gotS.Company, gotS.CompanyURL, gotS.DatePosted, gotS.EmploymentType})
	// Exactly the employer, not the posting title: the last breadcrumb is the
	// title and merely happens to contain the company name.
	assert.NotEqual(t, gotS.Title, gotS.Company)
	assert.NotEmpty(t, gotS.Description)
	assert.NotEmpty(t, gotS.JobInfo)
	assert.NotEmpty(t, gotS.CompanyInfo)
	// Both survive the missing JSON-LD: the date via #jsi-published-date-start,
	// the address via the 勤務地 row.
	require.Len(t, gotS.Locations, 1)
	assert.Equal(t,
		[2]string{"106-0041", "東京都港区麻布台一丁目3番1号 麻布台ヒルズ 森JPタワー 19階"},
		[2]string{gotS.Locations[0].PostalCode, gotS.Locations[0].Street},
	)

	_, err = c.JobDetail(t.Context(), MockSlugPaged, MockJobIDNotFound)
	assert.ErrorIs(t, err, ErrNotFound)
}
