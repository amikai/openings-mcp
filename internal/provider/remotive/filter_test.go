package remotive

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterJobs(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	res, err := c.ListJobs(t.Context())
	require.NoError(t, err)
	jobs := res.Jobs

	for _, tc := range []struct {
		name      string
		opts      FilterOptions
		wantLen   int
		wantTitle string
	}{
		{"zero", FilterOptions{}, 42, ""},
		// Only the first match carries it in the title; the others match via
		// tags/description.
		{"keyword", FilterOptions{Keyword: "devops"}, 3, "Senior DevOps Engineer"},
		{"category name", FilterOptions{Category: "Software Development"}, 10, ""},
		{"category slug", FilterOptions{Category: "software-development"}, 10, ""},
		{"company", FilterOptions{Company: "a.team"}, 2, ""},
		{"job type exact", FilterOptions{JobType: "contract"}, 3, ""},
		{"job type miss", FilterOptions{JobType: "contractor"}, 0, ""},
		{"location", FilterOptions{Location: "usa"}, 7, ""},
		// Keyword alone matches 3 jobs across 3 categories; the category filter
		// narrows those to 1.
		{"AND", FilterOptions{Keyword: "devops", Category: "artificial-intelligence"}, 1, "Senior AI Engineer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := FilterJobs(jobs, tc.opts)
			assert.Len(t, got, tc.wantLen)
			if tc.wantTitle != "" {
				assert.Equal(t, tc.wantTitle, got[0].Title)
			}
		})
	}
}
