package workingnomads

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, srv.Client())

	jobs, err := c.Jobs(t.Context())
	require.NoError(t, err)
	require.Len(t, jobs, 34)

	j := jobs[0]
	assert.Equal(t, "1734670", j.ID)
	assert.Equal(t, "Senior AI Engineer", j.Title)
	assert.Equal(t, "Lemon.io", j.Company)
	assert.Equal(t, "Development", j.Category)
	assert.Equal(t, []string{"python", "machine learning", "architecture", "software engineering", "startup"}, j.Tags)
	assert.NotEmpty(t, j.Location)
	assert.NotEmpty(t, j.Description)
	assert.False(t, j.PostedAt.IsZero())
	assert.Equal(t, "https://www.workingnomads.com/job/go/1734670/", j.URL)

	seen := make(map[string]bool)
	for _, job := range jobs {
		assert.False(t, seen[job.ID], "duplicate job ID %q", job.ID)
		seen[job.ID] = true
	}

	dev, err := c.Search(t.Context(), FilterOptions{Category: "Development"})
	require.NoError(t, err)
	require.NotEmpty(t, dev)
	for _, job := range dev {
		assert.Equal(t, "Development", job.Category)
	}

	got, err := c.Detail(t.Context(), j.ID)
	require.NoError(t, err)
	assert.Equal(t, j, *got)

	_, err = c.Detail(t.Context(), "no-such-job-id")
	require.Error(t, err)
}
