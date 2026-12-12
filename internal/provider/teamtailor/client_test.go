package teamtailor

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetJobs(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)

	res, err := c.GetJobs(t.Context())
	require.NoError(t, err)
	feed := res.(*CareerFeed)
	require.Len(t, feed.Items, 3)
	assert.Equal(t, "https://jsonfeed.org/version/1.1", feed.Version)
	assert.Equal(t, "Knauf Belgium", feed.Title)
	assert.Equal(t, "https://knaufsemea.teamtailor.com/jobs", feed.HomePageURL)
	assert.Equal(t, "https://knaufsemea.teamtailor.com/jobs.json", feed.FeedURL)

	job := feed.Items[0]
	assert.NotEmpty(t, job.ContentHTML)
	assert.True(t, job.DatePublished.Equal(time.Date(2026, 6, 11, 6, 19, 40, 0, time.UTC)))
	assert.Equal(t, CareerItem{
		ID: uuid.MustParse("a97df59d-7a99-4387-8956-8e032e8bf793"), Title: "Electromécanicien de maintenance (H/F/X)",
		URL:           "https://knaufsemea.teamtailor.com/jobs/7890179-electromecanicien-de-maintenance-h-f-x",
		DatePublished: job.DatePublished, ContentHTML: job.ContentHTML,
		Jobposting: JobPosting{JobLocation: []Place{{Address: PostalAddress{
			StreetAddress: NewNilString("Rue du Parc Industriel 1"), AddressLocality: "Engis",
			PostalCode: NewNilString("4480"), AddressCountry: "BE", AddressRegion: NewNilString("WE&I"),
		}}}},
	}, job)

	nfClient, err := NewClient(srv.URL + "/missing")
	require.NoError(t, err)
	nfRes, err := nfClient.GetJobs(t.Context())
	require.NoError(t, err)
	_, ok := nfRes.(*GetJobsNotFound)
	assert.True(t, ok)

	mlSrv := NewMissingLocationMockServer()
	t.Cleanup(mlSrv.Close)
	mlClient, err := NewClient(mlSrv.URL)
	require.NoError(t, err)
	mlRes, err := mlClient.GetJobs(t.Context())
	require.NoError(t, err)
	mlFeed := mlRes.(*CareerFeed)
	require.Len(t, mlFeed.Items, 2)
	assert.Empty(t, mlFeed.Items[0].Jobposting.JobLocation)
	assert.NotEmpty(t, mlFeed.Items[1].Jobposting.JobLocation)

	nullSrv := NewNullMockServer()
	t.Cleanup(nullSrv.Close)
	nullClient, err := NewClient(nullSrv.URL)
	require.NoError(t, err)
	nullRes, err := nullClient.GetJobs(t.Context())
	require.NoError(t, err)
	nullFeed := nullRes.(*CareerFeed)
	require.Len(t, nullFeed.Items, 1)
	assert.Equal(t, NilString{Null: true}, nullFeed.Items[0].Jobposting.JobLocation[0].Address.AddressRegion)
}
