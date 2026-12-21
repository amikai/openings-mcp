package herp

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

	res, err := c.GetCompany(ctx, GetCompanyParams{Slug: MockSlug})
	require.NoError(t, err)
	co := res.(*CompanyResponse).Company
	assert.Equal(t, []any{"株式会社Helpfeel", MockSlug, NewOptNilFloat64(33.3), NewOptNilInt(245)},
		[]any{co.CompanyName, co.CompanySlug, co.CompanyCumulativeFunding, co.CompanyNumberOfEmployees})
	require.NotEmpty(t, co.Directors)
	require.NotEmpty(t, co.FundingHistories)
	require.NotEmpty(t, co.NumberOfEmployeesHistories)
	require.NotEmpty(t, co.Jobs)
	// A posting carries the parsed salary bounds alongside the free text the
	// company wrote, and either bound can be missing on its own.
	job := co.Jobs[0]
	assert.Equal(t, []any{
		"ZluM2laebsdh",
		"100｜インサイドセールス",
		"正社員（期間の定めなし）",
		"2026-02-03T07:50:41.000Z",
		"2026-02-24T10:17:01.000Z",
		NewOptNilJobJobRemoteworkType(JobJobRemoteworkTypeFULLREMOTEWORK),
		[]JobJobEmploymentTypeIdsItem{JobJobEmploymentTypeIdsItemFULLTIME},
		true,
		NewOptNilInt(4000000),
		OptNilInt{Set: true, Null: true},
		NewOptNilSalaryPeriod(SalaryPeriodANNUAL),
	},
		[]any{
			job.ID,
			job.Name,
			job.FormOfEmployment,
			job.JobPublishedAt,
			job.UpdatedAt,
			job.JobRemoteworkType,
			job.JobEmploymentTypeIds,
			job.Salary.Set,
			job.Salary.Value.Minimum,
			job.Salary.Value.Maximum,
			job.Salary.Value.Period,
		})
	require.Len(t, job.JobRoles, 1)
	assert.Equal(t, []string{"inside_sales", "インサイドセールス", "セールス・事業開発"}, []string{job.JobRoles[0].ID, job.JobRoles[0].Name, job.JobRoles[0].ParentJobRoleName})
	// A posting can span prefectures, and only some entries name a city.
	require.Len(t, job.JobLocations, 2)
	assert.Equal(t, []any{
		"13",
		"東京都",
		NewOptNilString("中央区"),
		"京都府",
		OptNilString{Set: true, Null: true},
	},
		[]any{
			job.JobLocations[0].PrefCode,
			job.JobLocations[0].PrefName,
			job.JobLocations[0].CityName,
			job.JobLocations[1].PrefName,
			job.JobLocations[1].CityName,
		})

	// The upstream's only 404 body: a message with no usable detail.
	nf, err := c.GetCompany(ctx, GetCompanyParams{Slug: MockUnknownSlug})
	require.NoError(t, err)
	assert.Equal(t, NewOptString("Function"), nf.(*ErrorResponse).Error.Value.Message)

	// A company can publish a posting with no location of any kind and an
	// unparsed salary, so nothing below the free text is guaranteed.
	sres, err := c.GetCompany(ctx, GetCompanyParams{Slug: MockSparseSlug})
	require.NoError(t, err)
	var sparse Job
	for _, j := range sres.(*CompanyResponse).Company.Jobs {
		if j.ID == "zCbE82jVP-8s" {
			sparse = j
			break
		}
	}
	require.Equal(t, "zCbE82jVP-8s", sparse.ID)
	assert.Empty(t, sparse.Location)
	assert.Empty(t, sparse.JobLocations)
	assert.NotEmpty(t, sparse.Salary.Value.Text)
	assert.Equal(t, []any{
		OptNilJobJobRemoteworkType{Set: true, Null: true},
		true,
		OptNilInt{Set: true, Null: true},
		OptNilSalaryPeriod{Set: true, Null: true},
	},
		[]any{
			sparse.JobRemoteworkType,
			sparse.Salary.Set,
			sparse.Salary.Value.Minimum,
			sparse.Salary.Value.Period,
		})

	// The two application flags are independent: this company takes no
	// applications through the HERP Career media, yet its postings are open.
	mres, err := c.GetCompany(ctx, GetCompanyParams{Slug: MockMediaOptOutSlug})
	require.NoError(t, err)
	mco := mres.(*CompanyResponse).Company
	assert.Equal(t, NewOptNilBool(false), mco.CompanyIsApplicationEnabled)
	require.NotEmpty(t, mco.Jobs)
	for _, j := range mco.Jobs {
		assert.Equal(t, NewOptNilBool(true), j.IsApplicable)
	}

	lrsp, err := c.ListJobs(ctx, ListJobsParams{Page: NewOptInt(1), Limit: NewOptInt(2)})
	require.NoError(t, err)
	assert.Equal(t, 1, lrsp.Page)
	// total counts companies, not postings, and each row carries only a preview
	// of that company's board.
	assert.Greater(t, lrsp.Total, 2000)
	require.Len(t, lrsp.Companies, 2)
	for _, item := range lrsp.Companies {
		assert.NotEmpty(t, item.CompanySlug)
		assert.NotEmpty(t, item.CompanyName)
		assert.LessOrEqual(t, len(item.Jobs), 2)
		// The profile histories are exclusive to getCompany.
		assert.Empty(t, item.Directors)
		assert.Empty(t, item.FundingHistories)
	}

	require.NotEmpty(t, Companies)
	for _, item := range Companies {
		assert.NotEmpty(t, item.Name)
		assert.NotEmpty(t, item.Slug)
		assert.Equal(t, item, CompaniesBySlug[item.Slug])
	}
	assert.Equal(t, "https://herp.careers/careers/companies/notainc", Company{Slug: "notainc"}.CareersURL())
}
