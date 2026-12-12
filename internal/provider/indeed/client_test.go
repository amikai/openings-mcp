package indeed

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	return NewClient(srv.URL+"/graphql", srv.Client())
}

func TestJobsAndDetail(t *testing.T) {
	c, ctx := testClient(t), t.Context()

	got, err := c.Jobs(ctx, &JobsRequest{Keywords: "software engineer", Location: "Taipei", Country: "Taiwan", Limit: 5})
	require.NoError(t, err)
	require.Len(t, got.Jobs, 5)
	assert.NotEmpty(t, got.NextCursor)
	// Fixture mixes employment types with skill/benefit attributes; only
	// employment types must land in JobTypes.
	first := got.Jobs[0]
	assert.Equal(t, Job{
		Key:        "9d503ca7fe211430",
		Title:      "Senior Staff Engineer System Application Engineering",
		Company:    "Infineon Technologies",
		CompanyURL: "https://tw.indeed.com/cmp/Infineon-Technologies",
		Location:   first.Location,
		Country:    "Taiwan",
		JobURL:     "https://tw.indeed.com/viewjob?jk=9d503ca7fe211430",
		PostedDate: "2026-06-04",
		JobTypes:   []string{"Permanent", "Full-time"},
	}, first)

	// RangeType variants in jobs_rsp.json: unmarshaling any of these used
	// to abort the whole search with "unexpected concrete type ... AtLeast".
	for _, tc := range []struct {
		idx      int
		min, max float64
		interval string
	}{{1, 22.5, 27.5, "HOUR"}, {2, 15.0, 0.0, ""}, {3, 17.5, 17.5, ""}, {4, 0.0, 30.0, ""}} {
		comp := got.Jobs[tc.idx].Compensation
		require.NotNil(t, comp)
		assert.Equal(t, []float64{tc.min, tc.max}, []float64{comp.MinAmount, comp.MaxAmount})
		if tc.interval != "" {
			assert.Equal(t, tc.interval, comp.Interval)
		}
	}

	// An explicit RadiusMiles of 0 must not be rewritten to the 25-mile default.
	// The mock does not assert request variables, but the client path must
	// accept *int(0).
	zero := 0
	for _, tc := range []struct {
		name        string
		req         JobsRequest
		wantCountry string
		wantErr     bool
	}{
		{"filtered", JobsRequest{Keywords: "software engineer", Location: "Taipei", Country: "Taiwan", HoursOld: 24}, "Taiwan", false},
		{"default country", JobsRequest{Keywords: "software engineer"}, DefaultCountryName, false},
		{"zero radius", JobsRequest{Keywords: "software engineer", Location: "Taipei", Country: "Taiwan", RadiusMiles: &zero}, "Taiwan", false},
		{"unknown country", JobsRequest{Keywords: "x", Country: "Narnia"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := c.Jobs(ctx, &tc.req)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotEmpty(t, res.Jobs)
			assert.Equal(t, tc.wantCountry, res.Jobs[0].Country)
		})
	}

	// Formerly accepted via the jobspy table; live API rejects as invalid site.
	for _, name := range []string{"Slovenia", "Bangladesh"} {
		_, ok := CountryByName(name)
		assert.False(t, ok)
	}

	d, err := c.JobDetail(ctx, "Taiwan", "9d503ca7fe211430")
	require.NoError(t, err)
	require.NotNil(t, d)
	assert.Equal(t, []string{
		"9d503ca7fe211430", "Senior Staff Engineer System Application Engineering", "Infineon Technologies",
		"https://tw.indeed.com/viewjob?jk=9d503ca7fe211430", "https://www.infineon.com/", "10,000+",
		"Infineon Technologies", "2026-07-14", "Jochen Hanebeck", "", "",
	}, []string{
		d.Key, d.Title, d.Company, d.JobURL, d.CompanyWebsite, d.CompanyEmployees,
		d.Source, d.DateIndexed, d.CompanyCEO, d.DetailedSalary, d.WorkSchedule,
	})
	assert.Contains(t, d.CompanyLogo, "squarelogo")
	assert.Contains(t, d.ApplyURL, "jobs.infineon.com")
	assert.Contains(t, d.Description, "Your Role")
	assert.Contains(t, d.CompanyCEOPhoto, "ceophoto")
	assert.Contains(t, d.CompanyBannerImage, "headerimage")
	assert.Equal(t, Location{Country: "台灣", CountryCode: "TW", State: "TPE", City: "台北市", Formatted: "台北市"}, d.Location)
	assert.Equal(t, []string{"Permanent", "Full-time"}, d.JobTypes)
	assert.Equal(t, []string{"Neubiberg"}, d.CompanyAddresses)

	nf, err := c.JobDetail(ctx, "Taiwan", MockNotFoundJobKey)
	require.NoError(t, err)
	assert.Nil(t, nf)
	_, err = NewClient("https://example.invalid", nil).JobDetail(ctx, "", "9d503ca7fe211430")
	require.ErrorContains(t, err, "country is required")
	_, err = NewClient("https://example.invalid", nil).JobDetail(ctx, "Taiwan", "")
	assert.Error(t, err)

	attrs := []struct{ Key, Label string }{
		{"EY33Q", "Health insurance"}, {"CF3CP", "Full-time"}, {"GX2AS", "Cash register operations"},
		{"5QWDV", "Permanent"}, {"75GKK", "Part-time"}, {"NJXCK", "Contract"},
		{"VDTG7", "Internship"}, {"4HKF7", "Temporary"}, {"Y4JG9", "Entry level"},
	}
	assert.Equal(t, []string{"Full-time", "Permanent", "Part-time", "Contract", "Internship", "Temporary"}, jobTypesFromAttributes(attrs))
	assert.Nil(t, jobTypesFromAttributes(nil))
	assert.Nil(t, jobTypesFromAttributes([]struct{ Key, Label string }{{"EY33Q", "Health insurance"}}))
}
