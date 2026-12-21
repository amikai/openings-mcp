package himalayas

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	ctx := t.Context()

	res, err := c.BrowseJobs(ctx, BrowseJobsParams{Limit: NewOptInt(3)})
	require.NoError(t, err)
	assert.Equal(t, []any{0, 3, 92721, int64(1784404129)}, []any{res.Offset, res.Limit, res.TotalCount, res.UpdatedAt})
	require.Len(t, res.Jobs, 3)
	// updatedAt/pubDate/expiryDate are Unix seconds, not the officially
	// documented milliseconds (see the deviation note in openapi.yaml). The first
	// job discloses no salary: minSalary/maxSalary and currency are all null.
	// locationRestrictions is plain country-name strings, and
	// timezoneRestrictions numeric UTC offsets, not the officially documented
	// object/string shapes. guid doubles as the job's public posting URL and
	// equals applicationLink. The third job discloses a currency without salary
	// bounds.
	first, third := res.Jobs[0], res.Jobs[2]
	assert.Equal(t, []any{
		"Retail & Merchandising Coach",
		"Leland",
		"leland",
		JobEmploymentTypeContractor,
		[]JobSeniorityItem{JobSeniorityItemMidLevel},
		JobSalaryPeriodAnnual,
		true,
		true,
		true,
		[]string{"United States"},
		[]float64{-10, -9, -8, -7, -6, -5, 14},
		int64(1784404129),
		int64(1789588129),
		"https://himalayas.app/companies/leland/jobs/retail-merchandising-coach",
		first.GUID,
		"newfire-global-partners",
		"USD",
		true,
	},
		[]any{
			first.Title,
			first.CompanyName,
			first.CompanySlug,
			first.EmploymentType,
			first.Seniority,
			first.SalaryPeriod,
			first.MinSalary.Null,
			first.MaxSalary.Null,
			first.Currency.Null,
			first.LocationRestrictions,
			first.TimezoneRestrictions,
			first.PubDate,
			first.ExpiryDate,
			first.GUID,
			first.ApplicationLink,
			third.CompanySlug,
			third.Currency.Value,
			third.MinSalary.Null,
		})
	assert.Contains(t, first.Description, "<p")

	sres, err := c.SearchJobs(ctx, SearchJobsParams{Q: NewOptString("golang"), Sort: NewOptSearchJobsSort(SearchJobsSortRecent)})
	require.NoError(t, err)
	sgot := sres.(*JobsResponse)
	assert.Equal(t, []any{
		97,
		20,
		"Staff Software Engineer, Golang",
		"block-labs",
	}, []any{
		sgot.TotalCount,
		len(sgot.Jobs),
		sgot.Jobs[0].Title,
		sgot.Jobs[0].CompanySlug,
	})
	// Fractional UTC offsets like -3.5 and 5.5 decode as float64s.
	assert.Contains(t, sgot.Jobs[1].TimezoneRestrictions, -3.5)
	assert.Contains(t, sgot.Jobs[1].TimezoneRestrictions, 5.5)

	// country/employment_type/seniority are real server-side filters: the
	// fixture's totalCount narrows from 97 (q=golang alone) to 18, and every
	// returned job is Full Time at Senior level. A page may hold fewer than 20
	// jobs even when totalCount says more remain (see the pagination quirk in
	// openapi.yaml).
	fres, err := c.SearchJobs(ctx, SearchJobsParams{
		Q:              NewOptString("golang"),
		Country:        NewOptString("US"),
		EmploymentType: NewOptString("Full Time"),
		Seniority:      NewOptString("Senior"),
	})
	require.NoError(t, err)
	fgot := fres.(*JobsResponse)
	assert.Equal(t, 18, fgot.TotalCount)
	require.Len(t, fgot.Jobs, 15)
	for _, j := range fgot.Jobs {
		assert.Equal(t, JobEmploymentTypeFullTime, j.EmploymentType)
		assert.Contains(t, j.Seniority, JobSeniorityItemSenior)
	}

	cres, err := c.SearchJobs(ctx, SearchJobsParams{Company: NewOptString("leland")})
	require.NoError(t, err)
	cgot := cres.(*JobsResponse)
	assert.Equal(t, 133, cgot.TotalCount)
	require.Len(t, cgot.Jobs, 20)
	for _, j := range cgot.Jobs {
		assert.Equal(t, "leland", j.CompanySlug)
	}

	// An unrecognized company slug is rejected as an invalid filter with a 400,
	// not answered with an empty 200 result.
	for _, tc := range []struct {
		name    string
		params  SearchJobsParams
		wantErr string
	}{
		{"invalid country", SearchJobsParams{Country: NewOptString("Narnia")}, "Invalid country"},
		{"unknown company", SearchJobsParams{Company: NewOptString(MockUnknownCompany)}, "Invalid company"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eres, err := c.SearchJobs(ctx, tc.params)
			require.NoError(t, err)
			egot := eres.(*SearchError)
			assert.False(t, egot.Ok)
			assert.Equal(t, tc.wantErr, egot.Errors)
		})
	}
}
