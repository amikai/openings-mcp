package nodesk

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	defer srv.Close()
	c := NewClient(srv.URL, srv.URL, srv.Client())

	t.Run("search", func(t *testing.T) {
		res, err := c.Search(t.Context(), SearchOptions{Query: "golang"})
		require.NoError(t, err)
		require.Len(t, res.Jobs, 2)
		assert.Equal(t, 2, res.NbHits)
		assert.Equal(t, 1, res.NbPages)
		j := res.Jobs[0]
		assert.Equal(t, "proxify-senior-golang-developer-fullstack-be-heavy", j.ID)
		assert.Equal(t, "2f67e64031540e79ed83630faece1c53", j.ObjectID)
		assert.Equal(t, "Senior Golang Developer (Fullstack, BE-Heavy)", j.Title)
		assert.Equal(t, "Proxify", j.Company)
		assert.True(t, strings.HasPrefix(j.URL, "http") && strings.HasSuffix(j.URL, "/remote-jobs/proxify-senior-golang-developer-fullstack-be-heavy/"))
		assert.Equal(t, "Engineering", j.Role)
		assert.Equal(t, []string{"Contract", "Full-Time"}, j.Types)
		assert.Equal(t, "Golang", j.Keywords[len(j.Keywords)-1])
		assert.Equal(t, []string{"Worldwide"}, j.Regions)
		assert.Empty(t, j.BaseSalary)
		assert.Equal(t, "Featured", j.DateLabel)
		assert.True(t, j.Featured)
		assert.True(t, j.PublishedAt.Equal(time.Date(2026, 6, 19, 14, 15, 26, 0, time.UTC)))
		assert.True(t, strings.HasPrefix(j.LogoURL, "http"))
	})

	t.Run("empty query drops ad", func(t *testing.T) {
		res, err := c.Search(t.Context(), SearchOptions{})
		require.NoError(t, err)
		// The captured first page has 20 hits, one of which is the injected
		// advertisement record.
		require.Len(t, res.Jobs, 19)
		for _, j := range res.Jobs {
			assert.NotEqual(t, "NoGigiddy", j.Company)
			assert.True(t, j.ID != "" && !strings.Contains(j.ID, "/"))
		}
		assert.Equal(t, 186, res.NbHits)
		assert.Equal(t, 10, res.NbPages)
	})

	t.Run("filtered and empty", func(t *testing.T) {
		// The mock rejects any facetFilters encoding other than the one the
		// fixture was captured with, so this also pins the client's encoding.
		res, err := c.Search(t.Context(), SearchOptions{Filter: "remote-jobs/engineering", Region: "Remote - Europe"})
		require.NoError(t, err)
		require.Len(t, res.Jobs, 10)
		for _, j := range res.Jobs {
			assert.Contains(t, j.Regions, "Remote - Europe")
		}
		res, err = c.Search(t.Context(), SearchOptions{Query: "qqqzzzxx"})
		require.NoError(t, err)
		assert.Empty(t, res.Jobs)
		assert.Zero(t, res.NbHits)
	})

	t.Run("facets", func(t *testing.T) {
		f, err := c.Facets(t.Context())
		require.NoError(t, err)
		assert.Equal(t, 62, f.SearchFilters["remote-jobs/engineering"])
		assert.Len(t, f.Regions, 22)
	})

	t.Run("detail", func(t *testing.T) {
		d, err := c.Detail(t.Context(), "sticker-mule-software-engineer")
		require.NoError(t, err)
		assert.Equal(t, "sticker-mule-software-engineer", d.ID)
		assert.Equal(t, "Software engineer", d.Title)
		assert.Equal(t, "Sticker Mule", d.Company)
		assert.Len(t, d.CompanyLinks, 2)
		assert.Contains(t, d.DescriptionHTML, "<p>")
		assert.Equal(t, []string{"FULL_TIME"}, d.Types)
		assert.Equal(t, "TELECOMMUTE", d.LocationType)
		assert.Equal(t, []string{"Anywhere"}, d.Locations)
		require.NotNil(t, d.Salary)
		assert.Equal(t, Salary{Currency: "USD", Min: 150000, Max: 250000, Unit: "YEAR"}, *d.Salary)
		assert.Equal(t, time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC), d.DatePosted)
		assert.Equal(t, time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC), d.ValidThrough)
		assert.True(t, strings.HasPrefix(d.ApplyURL, "https://jobs.ashbyhq.com/stickermule/"))

		_, err = c.Detail(t.Context(), "no-such-job-slug")
		assert.ErrorContains(t, err, "not found")
	})
}
