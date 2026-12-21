package flowxtra

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	ctx := t.Context()

	res, err := c.ListJobs(ctx, ListJobsParams{PerPage: NewOptInt(3)})
	require.NoError(t, err)
	require.Len(t, res.Data.Data, 3)
	first := res.Data.Data[0]
	require.Len(t, first.EmploymentTypes, 1)
	// date_share is RFC3339 with fractional seconds (see openapi.yaml);
	// city_company may be empty while state/country are set. List rows always
	// carry the flowxtra.com apply URL (the detail endpoint serves the company's
	// own career-page URL instead).
	assert.Equal(t, []any{
		true,
		"200",
		1,
		39,
		3,
		116,
		"M88PB",
		"Operario/a de envasado",
		"Arogreen",
		"On-site",
		"EUR",
		true,
		NewNilFloat64(21000),
		true,
		true,
		"year",
		"",
		"Barcelona",
		"Spain",
		"Full-time",
		"https://flowxtra.com/apply/M88PB",
		"Remote",
	},
		[]any{
			res.Success,
			res.Message,
			res.Data.CurrentPage,
			res.Data.LastPage,
			res.Data.PerPage,
			res.Data.Total,
			first.HasID,
			first.Title,
			first.NameCompany,
			first.Workplace,
			first.Currency,
			first.DateShare.Equal(time.Date(2026, time.July, 23, 16, 22, 27, 0, time.UTC)),
			first.MinSalary,
			first.MaxSalary.Null,
			first.Salary.Null,
			first.RateSalary,
			first.CityCompany,
			first.StateCompany,
			first.CountryCompany,
			first.EmploymentTypes[0].Name,
			first.UrlJobApplay,
			res.Data.Data[1].Workplace,
		})

	// A search-key request returns a smaller board, not the full dump.
	fres, err := c.ListJobs(ctx, ListJobsParams{SearchKey: NewOptString("sales"), PerPage: NewOptInt(3)})
	require.NoError(t, err)
	require.NotEmpty(t, fres.Data.Data)
	assert.Equal(t, []any{
		4,
		"sales",
		"3S Spring",
		"Remote",
	}, []any{
		fres.Data.Total,
		fres.Data.Data[0].Title,
		fres.Data.Data[0].NameCompany,
		fres.Data.Data[0].Workplace,
	})

	// date_expired is present-but-null on open-ended postings. Detail serves the
	// company's own career-page apply URL.
	dres, err := c.GetJobDetail(ctx, GetJobDetailParams{HasId: "M88PB"})
	require.NoError(t, err)
	env := dres.(*JobDetailEnvelope)
	job := env.Data
	require.Len(t, job.JobTypeJob, 1)
	require.True(t, job.CompanyOffice.Set)
	off := job.CompanyOffice.Value
	assert.Equal(t, []any{
		true,
		"M88PB",
		"Operario/a de envasado",
		"On-site",
		NewOptNilString("Midlevel"),
		"EUR",
		true,
		NewNilFloat64(21000),
		"https://arogreen.postular.link/job/operarioa-de-envasado/M88PB",
		"Arogreen",
		NewOptNilString("https://www.arogreen.com"),
		NewOptNilString("postular.link"),
		"Full-time",
		NewOptNilString("Flassaders 18, Santa Perpètua de Mogoda"),
		true,
		"Spain",
		true,
		"Barcelona",
	},
		[]any{
			env.Success,
			job.HasID,
			job.Title,
			job.Workplace,
			job.Seniority,
			job.Currency,
			job.DateExpired.Null,
			job.MinSalary,
			job.UrlJobApplay,
			job.Company.Name,
			job.Company.Website,
			job.Company.CareerDomain,
			job.JobTypeJob[0].Name,
			off.Address,
			off.Country.Set,
			off.Country.Value.Name,
			off.State.Set,
			off.State.Value.Name,
		})
	assert.Contains(t, job.Description, "Arogreen")

	// An unknown id is a clean JSON 404.
	nfRes, err := c.GetJobDetail(ctx, GetJobDetailParams{HasId: "ZZZZZ99"})
	require.NoError(t, err)
	nf := nfRes.(*NotFoundError)
	assert.Equal(t, []any{false, "Central job not found"}, []any{nf.Success, nf.Message})
}
