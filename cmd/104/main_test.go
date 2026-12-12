package main

import (
	"bytes"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/job104"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildSearchParamsAndWriteDetail(t *testing.T) {
	got, err := buildSearchParams(searchFlags{keyword: "Golang"})
	require.NoError(t, err)
	assert.Equal(t, job104.SearchJobsParams{Keyword: job104.NewOptString("Golang")}, got)

	all, err := buildSearchParams(searchFlags{
		keyword:    "Golang",
		area:       "Taipei",
		ro:         "Full-time",
		order:      "Newest",
		edu:        []string{"University", "Master"},
		remoteWork: "Partial",
		s9:         []string{"Day", "Night"},
		jobexp:     []string{"Under1Year", "1To3Years"},
		page:       2,
	})
	require.NoError(t, err)
	assert.Equal(t, job104.SearchJobsParams{
		Keyword:    job104.NewOptString("Golang"),
		Area:       job104.NewOptSearchJobsArea(job104.AreaIDs["Taipei"]),
		Ro:         job104.NewOptSearchJobsRo(job104.SearchJobsRo1),
		Order:      job104.NewOptSearchJobsOrder(job104.SearchJobsOrder2),
		Page:       job104.NewOptInt(2),
		Edu:        []job104.SearchJobsEduItem{job104.SearchJobsEduItem4, job104.SearchJobsEduItem5},
		RemoteWork: job104.NewOptSearchJobsRemoteWork(job104.SearchJobsRemoteWork2),
		S9:         []job104.SearchJobsS9Item{job104.SearchJobsS9Item1, job104.SearchJobsS9Item2},
		Jobexp:     []job104.SearchJobsJobexpItem{job104.SearchJobsJobexpItem1, job104.SearchJobsJobexpItem3},
	}, all)

	empty, err := buildSearchParams(searchFlags{})
	require.NoError(t, err)
	assert.False(t, empty.Page.Set)

	for _, tc := range []struct {
		flags searchFlags
		want  string
	}{
		{searchFlags{edu: []string{"Bogus"}}, "--edu"},
		{searchFlags{s9: []string{"Bogus"}}, "--s9"},
		{searchFlags{jobexp: []string{"Bogus"}}, "--jobexp"},
	} {
		_, err := buildSearchParams(tc.flags)
		require.ErrorContains(t, err, tc.want)
	}

	d := &job104.JobDetailResponse{}
	d.Data.Header.JobName = job104.NewNilString("Go Engineer")
	d.Data.JobDetail.JobDescription = job104.NewOptNilString("Build Go services")
	d.Data.JobDetail.Salary = job104.NewOptNilString("60k-80k")
	d.Data.Condition.WorkExp = job104.NewOptNilString("3 years")
	d.Data.Condition.Edu = job104.NewOptNilString("Bachelor")
	var buf bytes.Buffer
	writeDetail(&buf, d)
	for _, want := range []string{"Salary: 60k-80k", "Experience: 3 years | Education: Bachelor", "Build Go services"} {
		assert.Contains(t, buf.String(), want)
	}
}
