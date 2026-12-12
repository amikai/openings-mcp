package main

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/amikai/openings-mcp/internal/ats"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseProvidersAndBuildAdapters(t *testing.T) {
	for _, p := range []string{"teamtailor", "oracle"} {
		got, err := parseProviders("workday," + p)
		require.NoError(t, err)
		assert.Equal(t, []string{p, "workday"}, got)

		adapters, err := buildAdapters([]string{p})
		require.NoError(t, err)
		require.Len(t, adapters, 1)
		assert.Equal(t, p, adapters[0].Name())
	}
}

// fakeAdapter serves canned Search/Detail outcomes and records the Detail
// probe's arguments.
type fakeAdapter struct {
	searchRes               *ats.SearchResult
	searchErr, detailErr    error
	detailCalls             int
	detailSlug, detailJobID string
}

func (f *fakeAdapter) Name() string                                           { return "fake" }
func (f *fakeAdapter) Roster() []ats.CompanyInfo                              { return nil }
func (f *fakeAdapter) ParseCareersURL(*url.URL) (string, bool)                { return "", false }
func (f *fakeAdapter) CareersURL(string) (string, bool)                       { return "", false }
func (f *fakeAdapter) Filters(context.Context, string) (ats.FilterSet, error) { return nil, nil }
func (f *fakeAdapter) Search(context.Context, string, ats.SearchParams) (*ats.SearchResult, error) {
	return f.searchRes, f.searchErr
}

func (f *fakeAdapter) Detail(_ context.Context, slug, jobID string) (*ats.JobDetail, error) {
	f.detailCalls++
	f.detailSlug, f.detailJobID = slug, jobID
	if f.detailErr != nil {
		return nil, f.detailErr
	}
	return &ats.JobDetail{JobID: jobID}, nil
}

func searchResult(total int, jobIDs ...string) *ats.SearchResult {
	res := &ats.SearchResult{TotalCount: total}
	for _, id := range jobIDs {
		res.Jobs = append(res.Jobs, ats.JobSummary{JobID: id})
	}
	return res
}

func TestCheckDo(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		fake                             fakeAdapter
		wantStatus                       string
		wantJobs, wantCalls              int
		wantSlug, wantJobID              string
		wantDetailSubstr                 []string
		wantDetailEmpty, wantDetailExist bool
	}{
		{"probes detail on first job", fakeAdapter{searchRes: searchResult(42, "job-1", "job-2")}, statusOK, 42, 1, "acme", "job-1", nil, true, false},
		{
			"reports detail failure",
			fakeAdapter{searchRes: searchResult(42, "job-1"), detailErr: errors.New("unrecognized detail page")},
			statusDetailError,
			42,
			1,
			"acme",
			"job-1",
			[]string{"job-1", "unrecognized detail page"},
			false,
			false,
		},
		{"skips detail when zero jobs", fakeAdapter{searchRes: searchResult(0)}, statusOK, 0, 0, "", "", nil, true, false},
		{"reports unprobeable page", fakeAdapter{searchRes: searchResult(42)}, statusDetailError, 42, 0, "", "", nil, false, true},
		{"skips detail when search fails", fakeAdapter{searchErr: errors.New("boom")}, statusError, 0, 0, "", "", []string{"boom"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := tc.fake
			r := (check{
				adapter: &fake,
				company: "Acme",
				slug:    "acme",
			}).do(t.Context(), time.Minute)
			assert.Equal(t, tc.wantStatus, r.Status)
			assert.Equal(t, tc.wantJobs, r.Jobs)
			assert.Equal(t, tc.wantCalls, fake.detailCalls)
			assert.Equal(t, tc.wantSlug, fake.detailSlug)
			assert.Equal(t, tc.wantJobID, fake.detailJobID)
			if tc.wantDetailEmpty {
				assert.Empty(t, r.Detail)
			}
			if tc.wantDetailExist {
				assert.NotEmpty(t, r.Detail)
			}
			for _, s := range tc.wantDetailSubstr {
				assert.Contains(t, r.Detail, s)
			}
		})
	}
}

func TestTallyCountsDetailErrorAsError(t *testing.T) {
	ok, errs, zero := tally([]result{
		{Status: statusOK, Jobs: 3},
		{Status: statusOK, Jobs: 0},
		{Status: statusDetailError, Jobs: 7},
		{Status: statusError},
	})
	assert.Equal(t, []int{2, 2, 1}, []int{ok, errs, zero})
}
