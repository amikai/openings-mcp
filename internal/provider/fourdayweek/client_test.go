package fourdayweek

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

	res, err := c.SearchJobs(ctx, SearchJobsParams{Limit: NewOptInt(2)})
	require.NoError(t, err)
	list := res.(*JobList)
	assert.Equal(t, []any{1, 2, 22207, true}, []any{list.Page, list.Limit, list.Total, list.HasMore})
	require.Len(t, list.Data, 2)
	first := list.Data[0]
	require.Len(t, first.Locations, 1)
	assert.Equal(t, []any{
		"material-project-manager-at-general-atomics-6b4b2cac",
		"Material Project Manager",
		JobWorkArrangementOnsite,
		"9_day_fortnight",
		"Poway",
		"United States",
		"onsite",
		true,
		"general-atomics",
		"onsite",
		false,
	},
		[]any{
			first.Slug,
			first.Title.Value,
			first.WorkArrangement,
			first.ScheduleType.Value,
			first.Locations[0].City.Value,
			first.Locations[0].Country.Value,
			first.Locations[0].WorkArrangement.Value,
			first.Locations[0].IsPrimary.Value,
			first.Company.Value.Slug,
			first.Company.Value.RemoteLevel.Value,
			first.Company.Value.HiresWorldwide.Value,
		})
	// schedule_type stays a plain string: the upstream documents the domain in
	// prose but leaves the field open. Descriptions are Markdown, never HTML.
	assert.Contains(t, first.Description.Value, "## ")
	assert.NotContains(t, first.Description.Value, "<p")

	// The filters narrow the board server-side, from 22207 to 3.
	fres, err := c.SearchJobs(ctx, SearchJobsParams{
		WorkArrangement: NewOptString("remote"),
		Country:         NewOptString("Germany"),
		Schedule:        NewOptString("4_day_week"),
		Limit:           NewOptInt(2),
	})
	require.NoError(t, err)
	flist := fres.(*JobList)
	assert.Equal(t, 3, flist.Total)
	require.Len(t, flist.Data, 2)
	for _, job := range flist.Data {
		assert.Equal(t, JobWorkArrangementRemote, job.WorkArrangement)
		assert.Equal(t, "4_day_week", job.ScheduleType.Value)
	}
	// country matches any location regardless of that location's own
	// arrangement, so the filter pair does not mean "remote-workable from
	// Germany": this job's German location is an onsite Berlin office and its
	// remote-allowed location is France.
	leaked := flist.Data[1]
	require.Len(t, leaked.Locations, 2)
	assert.Equal(t, []string{
		"Netherlands",
		"France",
		"remote",
		"Germany",
		"onsite",
	},
		[]string{
			leaked.Company.Value.Country.Value,
			leaked.Locations[0].Country.Value,
			leaked.Locations[0].WorkArrangement.Value,
			leaked.Locations[1].Country.Value,
			leaked.Locations[1].WorkArrangement.Value,
		})

	// An unrecognized sort is a hard 400, not a fallback to the default.
	ires, err := c.SearchJobs(ctx, SearchJobsParams{Sort: NewOptSearchJobsSort("bogus")})
	require.NoError(t, err)
	assert.Equal(t, []any{400, "invalid sort"}, []any{ires.(*ErrorResponse).Error.Code, ires.(*ErrorResponse).Error.Message})

	dres, err := c.GetJob(ctx, GetJobParams{Slug: MockJobSlug})
	require.NoError(t, err)
	job := dres.(*Job)
	// Fully remote with no office: locations is absent, not empty, which is why
	// it cannot be a required field. Salary is in cents, unlike the whole-dollar
	// salary_min/salary_max query filters: 16459500 is $164,595/year.
	assert.Empty(t, job.Locations)
	assert.Equal(t, []any{
		MockJobSlug,
		"Senior Infrastructure Engineer",
		JobWorkArrangementRemote,
		JobContractTypePermanent,
		32,
		[]string{"UTC+0"},
		int64(16459500),
		int64(21274400),
		"USD",
		JobSalaryPeriodYear,
		"asynchronous-communication",
		"buffer",
		"fully-remote",
		true,
	},
		[]any{
			job.Slug,
			job.Title.Value,
			job.WorkArrangement,
			job.ContractType.Value,
			job.HoursPerWeekMin.Value,
			job.Timezones,
			job.SalaryMin.Value,
			job.SalaryMax.Value,
			job.SalaryCurrency.Value,
			job.SalaryPeriod.Value,
			job.Skills[0].Slug,
			job.Company.Value.Slug,
			job.Company.Value.RemoteLevel.Value,
			job.Company.Value.HiresWorldwide.Value,
		})

	nf, err := c.GetJob(ctx, GetJobParams{Slug: MockUnknownJobSlug})
	require.NoError(t, err)
	assert.Equal(t, []any{404, "Job not found"}, []any{nf.(*ErrorResponse).Error.Code, nf.(*ErrorResponse).Error.Message})
}
