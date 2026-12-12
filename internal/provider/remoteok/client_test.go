package remoteok

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)

	feed, err := c.GetJobs(t.Context(), GetJobsParams{})
	require.NoError(t, err)
	require.Len(t, feed, 7)

	legal, ok := feed[0].GetLegalNotice()
	require.True(t, ok)
	assert.Equal(t, int64(1784395677), legal.LastUpdated)
	assert.True(t, strings.HasPrefix(legal.Legal, "API Terms of Service:"))

	job, ok := feed[1].GetJob()
	require.True(t, ok)
	assert.Equal(t, "1134996", job.ID)
	assert.Equal(t, NewOptInt64(1784311668), job.Epoch)
	assert.Equal(t, NewOptString("2026-07-17T18:07:48+00:00"), job.Date)
	assert.Equal(t, NewOptString("Orchestrate Consulting Group"), job.Company)
	assert.Equal(t, NewOptString("Patient Access Scheduler Centralized Scheduling FT 8 30A 5P"), job.Position)
	assert.Len(t, job.Tags, 15)
	assert.Contains(t, job.Description.Value, "SOOTHINGLY")
	assert.Equal(t, NewOptString("Los Angeles, "), job.Location)
	assert.Equal(t, NewOptInt(0), job.SalaryMin)
	assert.Equal(t, NewOptInt(0), job.SalaryMax)

	last, ok := feed[6].GetJob()
	require.True(t, ok)
	assert.Equal(t, "1134871", last.ID)
	assert.Equal(t, NewOptBool(true), last.Original)

	empty, err := c.GetJobs(t.Context(), GetJobsParams{Tags: []string{MockUnknownTag}})
	require.NoError(t, err)
	require.Len(t, empty, 1)
	assert.True(t, empty[0].IsLegalNotice())
}

// TestGetJobsTags pins the query encoding: multiple tags are comma-joined
// into a single tags parameter, the format the real feed ANDs.
func TestGetJobsTags(t *testing.T) {
	srv := mockhttp.Server(map[string]http.HandlerFunc{
		"/api": func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, []string{"golang,react"}, r.URL.Query()["tags"])
			mockhttp.WriteJSON(w, http.StatusOK, mockJobsTagsRsp)
		},
	})
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)

	feed, err := c.GetJobs(t.Context(), GetJobsParams{Tags: []string{"golang", "react"}})
	require.NoError(t, err)
	require.Len(t, feed, 6)
	assert.True(t, feed[0].IsLegalNotice())
	for _, el := range feed[1:] {
		job, ok := el.GetJob()
		require.True(t, ok)
		assert.Contains(t, job.Tags, "golang")
	}
}
