package google

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	defer srv.Close()
	c := NewClient(srv.URL, srv.Client())

	gotJobs, err := c.Jobs(t.Context(), &JobsRequest{
		Query:          "software engineer",
		Locations:      []string{"Taiwan"},
		EmploymentType: []string{"FULL_TIME"},
		SortBy:         "date",
		Page:           1,
	})
	require.NoError(t, err)
	assert.Equal(t, &JobsResponse{Jobs: wantJobs}, gotJobs)

	gotDetail, err := c.JobDetail(t.Context(), "106863362666570438")
	require.NoError(t, err)
	assert.Equal(t, wantDetail, gotDetail)
}
