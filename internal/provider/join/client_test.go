package join

import (
	"strings"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/roster"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJoin(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, ctx := NewClient(srv.URL, srv.Client()), t.Context()

	got, err := c.Jobs(ctx, MockCompanyID)
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, Job{
		IdParam:        MockJobIdParam,
		Title:          "Senior Software Engineer (Backend/LLM Infrastructure)",
		Status:         "ONLINE",
		WorkplaceType:  "ONSITE",
		RemoteType:     got[0].RemoteType,
		CreatedAt:      got[0].CreatedAt,
		UpdatedAt:      got[0].UpdatedAt,
		City:           "Berlin",
		Country:        "Germany",
		Category:       "Software Development",
		EmploymentType: "Employee",
	}, got[0])
	assert.False(t, got[0].CreatedAt.IsZero())

	empty, err := c.Jobs(ctx, MockEmptyCompanyID)
	require.NoError(t, err)
	assert.Empty(t, empty)

	d, err := c.JobDetail(ctx, MockJobSlug, MockJobIdParam)
	require.NoError(t, err)
	assert.Equal(t, "Senior Software Engineer (Backend/LLM Infrastructure)", d.Title)
	assert.Equal(t, MockJobIdParam, d.IdParam)
	assert.Equal(t, "ONSITE", d.WorkplaceType)
	for _, sub := range []string{"Routine Labs", "## Tasks", "## Skills"} {
		assert.Contains(t, d.Description, sub)
	}

	remote, err := c.JobDetail(ctx, MockRemoteJobSlug, MockRemoteJobIdParam)
	require.NoError(t, err)
	assert.Equal(t, "REMOTE", remote.WorkplaceType)
	assert.Equal(t, "ANYWHERE", remote.RemoteType)
	// city/country still carry the employer's base location even though
	// the role has no location restriction — a caller must not treat
	// City alone as "this job is on-site there" (see API.md).
	assert.Equal(t, "Berlin", remote.City)
	assert.NotEmpty(t, remote.Country)

	_, err = c.JobDetail(ctx, "join", "00000000-nonexistent-job")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = c.JobDetail(ctx, "join", "")
	require.Error(t, err)

	co, err := c.ResolveCompany(ctx, MockJobSlug)
	require.NoError(t, err)
	assert.Equal(t, &Company{ID: MockCompanyID, Name: "Routine Labs", Slug: MockJobSlug}, co)
	_, err = c.ResolveCompany(ctx, "nonexistent-company-xyz")
	require.ErrorIs(t, err, ErrNotFound)

	legacy := buildDescription(&nextDataJob{Intro: "Intro text.", Tasks: "Do things.", Requirements: "Know things."})
	assert.Contains(t, legacy, "Intro text.")
	assert.Contains(t, legacy, "## Tasks\n\nDo things.")
	assert.Contains(t, legacy, "## Skills\n\nKnow things.")
	assert.NotContains(t, legacy, "## Benefits")
	unified := buildDescription(&nextDataJob{
		UnifiedDescription: true,
		Description:        "Whole body in one field.",
		Intro:              "should be ignored",
	})
	assert.Equal(t, "Whole body in one field.", unified)

	// A duplicate slug must resolve to the roster's first row, or search and
	// detail would report different names for one slug.
	idx := roster.Index([]RosterCompany{
		{Name: "Acme Inc (old listing)", Slug: "acme"},
		{Name: "Acme Inc (new listing)", Slug: "acme"},
	}, func(r RosterCompany) string { return r.Slug })
	assert.Equal(t, "Acme Inc (old listing)", idx["acme"].Name)
	// A duplicate slug (same company added twice) is a data bug in
	// companies.yaml, not something Index should silently paper over.
	require.NotEmpty(t, Companies)
	seen := make(map[string]string, len(Companies))
	for _, rc := range Companies {
		assert.NotZero(t, rc.CompanyID)
		assert.NotEmpty(t, rc.Slug)
		slug := strings.ToLower(rc.Slug)
		assert.NotContains(t, seen, slug)
		seen[slug] = rc.Name
	}
	assert.Equal(t, "https://join.com/companies/routinelabs", RosterCompany{Name: "Routine Labs", Slug: "routinelabs"}.CareersURL())
}
