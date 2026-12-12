package foxconn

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

	// A workplaceCode-filtered list. The five always-present fields decode as
	// plain (non-optional) values, and job_type/job_type_name are populated on
	// the list endpoint (the opposite of the detail endpoint, see below). The
	// second job carries the optional loc_desc; the first does not.
	jobs, err := c.ListJobVacancies(ctx, ListJobVacanciesParams{WorkplaceCode: NewOptString("CH")})
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	first := jobs[0]
	assert.Equal(t, []any{
		"8c1889c0bda64b18b9725e0a94aa2eae",
		"PP21081600019",
		"【A事業群】 設備採購工程師/主管",
		"CH",
		"大陸",
		NewOptNilString("TALENTS,MA"),
		NewOptNilString("新幹班,一般招募(社招/顧問)"),
		NewOptNilString("鄭州"),
	},
		[]any{first.ID, first.JobNo, first.JobName, first.Loc, first.LocName, first.JobType, first.JobTypeName, jobs[1].LocDesc})
	_, ok := first.LocDesc.Get()
	assert.False(t, ok)

	// keywords= is a real server-side filter that narrows the full ~953-job board
	// down to a handful, not an ignored parameter.
	kwJobs, err := c.ListJobVacancies(ctx, ListJobVacanciesParams{Keywords: NewOptString("ADAS")})
	require.NoError(t, err)
	require.Len(t, kwJobs, 6)
	for _, j := range kwJobs {
		assert.NotEmpty(t, j.JobNo)
	}

	// The no-404 quirk: an unknown/invalid filter value is HTTP 200 with an
	// empty array, not an error.
	empty, err := c.ListJobVacancies(ctx, ListJobVacanciesParams{WorkplaceCode: NewOptString("ZZZINVALID")})
	require.NoError(t, err)
	assert.Empty(t, empty)

	// The documented list/detail null flip: job_type/job_type_name are null here
	// even though they were populated on the list endpoint for this same job,
	// while many detail-only fields (edu_level, treat_desc, expect_date, ...)
	// are now set.
	dres, err := c.GetJobVacancy(ctx, GetJobVacancyParams{ID: MockDetailID})
	require.NoError(t, err)
	got := dres.(*JobVacancy)
	assert.Equal(t, []any{
		MockDetailID,
		"PP26022700001",
		NewOptNilString("C"),
		NewOptNilString("大學(含)以上"),
		NewOptNilString("面議"),
		NewOptNilString("2026-02-27T00:00:00+08:00"),
	},
		[]any{got.ID, got.JobNo, got.EduLevel, got.EduLevelNameAndDesc, got.TreatDesc, got.ExpectDate})
	_, ok1 := got.JobType.Get()
	_, ok2 := got.JobTypeName.Get()
	assert.False(t, ok1 || ok2)
	desc, ok := got.Desc3.Get()
	require.True(t, ok)
	assert.Contains(t, desc, "CAN/LIN")

	// An unknown detail id is an RFC 7807 problem+json 404 returning a
	// ProblemDetails, not a JobVacancy: the opposite of the list endpoint's
	// empty-array-no-404 behavior. traceId is per-request and unstable, so it is
	// deliberately not asserted.
	nfRes, err := c.GetJobVacancy(ctx, GetJobVacancyParams{ID: MockNotFoundID})
	require.NoError(t, err)
	nf := nfRes.(*ProblemDetails)
	assert.Equal(t, []any{NewOptInt(404), NewOptString("Not Found")}, []any{nf.Status, nf.Title})

	wp, err := c.ListWorkplaceCodes(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, wp)
	assert.Equal(t, []string{"TA", "台灣"}, []string{wp[0].Code, wp[0].Name})

	tz, err := c.ListTalentZoneCodes(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, tz)
	assert.Equal(t, []string{"IAI_KS", "高雄軟體研發中心專區"}, []string{tz[0].Code, tz[0].Name})
}
