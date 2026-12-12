package rippling

import (
	"net/url"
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

	res, err := c.ListJobs(t.Context(), ListJobsParams{BoardSlug: "pythian"})
	require.NoError(t, err)
	entries := []JobListEntry(*res.(*ListJobsOKApplicationJSON))
	require.Len(t, entries, 33)

	// The list carries one entry per (job, workLocation) pair: 33 entries
	// but only 12 distinct jobs on this board.
	distinct := make(map[string]struct{})
	for _, e := range entries {
		distinct[e.UUID.Value] = struct{}{}
	}
	assert.Len(t, distinct, 12)

	u, err := url.Parse("https://ats.rippling.com/pythian/jobs/144f31c4-38a4-4666-97b4-2c88a3f123da")
	require.NoError(t, err)
	assert.Equal(t, JobListEntry{
		UUID:         NewOptString("144f31c4-38a4-4666-97b4-2c88a3f123da"),
		Name:         NewOptString("DevOps Engineer"),
		Department:   NewOptLabeledValue(LabeledValue{ID: NewOptString("Managed Services"), Label: NewOptString("Managed Services")}),
		URL:          NewOptURI(*u),
		WorkLocation: NewOptLabeledValue(LabeledValue{ID: NewOptString("Poland"), Label: NewOptString("Poland")}),
	}, entries[0])

	unknownRes, err := c.ListJobs(t.Context(), ListJobsParams{BoardSlug: "this-board-does-not-exist-xyz"})
	require.NoError(t, err)
	assert.Equal(t, NewOptString("RESOURCE_NOT_FOUND"), unknownRes.(*BoardNotFoundError).ErrorCode)

	jobRes, err := c.GetJob(t.Context(), GetJobParams{BoardSlug: "pythian", JobUUID: "144f31c4-38a4-4666-97b4-2c88a3f123da"})
	require.NoError(t, err)
	got := jobRes.(*JobDetail)
	tm, err := time.Parse(time.RFC3339, "2026-06-25T09:07:41.686-07:00")
	require.NoError(t, err)
	assert.Equal(t, NewOptString("144f31c4-38a4-4666-97b4-2c88a3f123da"), got.UUID)
	assert.Equal(t, NewOptString("DevOps Engineer"), got.Name)
	assert.Equal(t, NewOptString("Pythian"), got.CompanyName)
	assert.Equal(t, NewOptDateTime(tm), got.CreatedOn)
	assert.Equal(t, []string{"India", "United Kingdom", "Poland", "Spain", "Romania"}, got.WorkLocations)
	assert.Equal(t, NewOptDepartment(Department{Name: NewOptString("SRE"), BaseDepartment: NewOptString("Managed Services"), DepartmentTree: []string{"Managed Services", "SRE"}}), got.Department)
	// label carries the machine enum, id the human label — the swap
	// documented on the EmploymentType schema.
	assert.Equal(t, NewOptEmploymentType(EmploymentType{Label: NewOptNilString("SALARIED_FT"), ID: NewOptString("Employee (Full-Time)")}), got.EmploymentType)
	assert.Equal(t, NewOptURI(*u), got.URL)
	assert.Empty(t, got.PayRangeDetails)
	assert.Contains(t, got.Description.Value.Company.Value, "Pythian")
	assert.Contains(t, got.Description.Value.Role.Value, "DevOps")

	missingRes, err := c.GetJob(t.Context(), GetJobParams{BoardSlug: "pythian", JobUUID: "1b2c3d4e-5f60-4789-8abc-def012345678"})
	require.NoError(t, err)
	assert.Equal(t, NewOptBool(false), missingRes.(*JobNotFoundError).Ok)
}
