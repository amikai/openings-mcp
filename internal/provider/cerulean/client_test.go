package cerulean

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchAndDetail(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	res, err := c.SearchJobs(t.Context(), SearchJobsParams{Limit: NewOptInt32(1)})
	require.NoError(t, err)
	require.Len(t, res.Results, 1)
	job := res.Results[0]
	detail, err := c.GetJob(t.Context(), GetJobParams{Slug: job.Slug})
	require.NoError(t, err)
	assert.Equal(t, job.URL.String(), detail.Job.URL.String())
	assert.NotEmpty(t, detail.Description.Or(""))
	_, err = c.GetJob(t.Context(), GetJobParams{Slug: "unknown-openings-mcp-job"})
	var upstream *ErrorBodyStatusCode
	require.ErrorAs(t, err, &upstream)
	assert.Equal(t, http.StatusNotFound, upstream.StatusCode)
	assert.Equal(t, "not_found", upstream.Response.Error.Code)
}

func TestSearchRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "/api/search", r.URL.Path)
		assert.Equal(t, "amikai/openings-mcp (+https://github.com/amikai/openings-mcp)", r.UserAgent())
		assert.Equal(t, url.Values{
			"brand":           {"Tiffany & Co."},
			"query":           {"client advisor"},
			"location":        {"Paris"},
			"country":         {"FR"},
			"employment-type": {"full-time"},
			"seniority-level": {"manager"},
			"industry":        {"fashion-apparel-leather"},
			"department":      {"retail-operations"},
			"site":            {"fr-fr"},
			"limit":           {"3"},
			"offset":          {"6"},
		}, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		data, err := captured.ReadFile("testdata/filtered.json")
		if !assert.NoError(t, err) {
			return
		}
		_, err = w.Write(data)
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(IdentifiedClient{Client: srv.Client()}))
	require.NoError(t, err)
	_, err = c.SearchJobs(t.Context(),
		SearchJobsParams{
			Brand:          NewOptString("Tiffany & Co."),
			Query:          NewOptString("client advisor"),
			Location:       NewOptString("Paris"),
			Country:        NewOptString("FR"),
			EmploymentType: NewOptString("full-time"),
			SeniorityLevel: NewOptString("manager"),
			Industry:       NewOptString("fashion-apparel-leather"),
			Department:     NewOptString("retail-operations"),
			Site:           NewOptString("fr-fr"),
			Limit:          NewOptInt32(3),
			Offset:         NewOptInt32(6),
		})
	require.NoError(t, err)
}
