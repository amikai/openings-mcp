package smartrecruiters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)

	res, err := c.ListPostings(t.Context(), ListPostingsParams{CompanyIdentifier: "equinox"})
	require.NoError(t, err)
	assert.Equal(t, 0, res.Offset)
	assert.Equal(t, 5, res.Limit)
	assert.Equal(t, 662, res.TotalFound)
	require.Len(t, res.Content, 5)

	first := res.Content[0]
	assert.Equal(t, NewOptString("744000137225639"), first.ID)
	assert.Equal(t, NewOptString("Female Locker Room Associate, Houston"), first.Name)
	assert.Equal(t, NewOptString("REF3410P"), first.RefNumber)
	assert.Equal(t, NewOptCompany(Company{Identifier: NewOptString("Equinox"), Name: NewOptString("Equinox")}), first.Company)
	assert.Equal(t, NewOptPostingLocation(PostingLocation{
		City: NewOptString("Houston"), Region: NewOptString("TX"), Country: NewOptString("us"),
		Remote: NewOptBool(false), Hybrid: NewOptBool(false),
		Latitude: NewOptString("29.7604267"), Longitude: NewOptString("-95.3698028"),
		FullLocation: NewOptString("Houston, TX, United States"),
	}), first.Location)
	assert.Equal(t, NewOptIndustry(Industry{ID: NewOptString("health_wellness_fitness"), Label: NewOptString("Health, Wellness And Fitness")}), first.Industry)
	// department.id is a quoted string on the list endpoint — the opposite
	// shape from the same posting's detail response.
	depStr, isStr := first.Department.Value.ID.Value.GetString()
	assert.True(t, isStr)
	assert.Equal(t, "660916", depStr)
	assert.Equal(t, NewOptString("Club - Staff"), first.Department.Value.Label)
	assert.Equal(t, NewOptFunction(Function{ID: NewOptString("other"), Label: NewOptString("Other")}), first.Function)
	assert.Equal(t, NewOptTypeOfEmployment(TypeOfEmployment{ID: NewOptString("part-time"), Label: NewOptString("Part-time")}), first.TypeOfEmployment)
	// The live API sends `label`, not the officially documented `name` —
	// see the ExperienceLevel deviation note in openapi.yaml.
	assert.Equal(t, NewOptExperienceLevel(ExperienceLevel{ID: NewOptExperienceLevelID(ExperienceLevelIDNotApplicable), Label: NewOptString("Not Applicable")}), first.ExperienceLevel)
	require.Len(t, first.CustomField, 5)
	assert.Equal(t, CustomField{FieldId: NewOptString("58b7e4d3e4b09a6d37a0cdc3"), FieldLabel: NewOptString("Department"), ValueId: NewOptString("660916"), ValueLabel: NewOptString("Club - Staff")}, first.CustomField[3])
	assert.Equal(t, NewOptVisibility(VisibilityPUBLIC), first.Visibility)
	assert.Equal(t, NewOptString("https://api.smartrecruiters.com/v1/companies/equinox/postings/744000137225639"), first.Ref)
	assert.Equal(t, NewOptLanguage(Language{Code: NewOptString("en"), Label: NewOptString("English"), LabelNative: NewOptString("English (US)")}), first.Language)

	// q= is modeled as a real server-side filter rather than an ignored
	// parameter: the fixture's totalFound narrows from 662 to 138, and every
	// returned title contains "trainer".
	filtered, err := c.ListPostings(t.Context(), ListPostingsParams{CompanyIdentifier: "equinox", Q: NewOptString("trainer")})
	require.NoError(t, err)
	assert.Equal(t, 138, filtered.TotalFound)
	require.Len(t, filtered.Content, 3)
	for _, p := range filtered.Content {
		assert.Contains(t, p.Name.Value, "Trainer")
	}

	// No-404 quirk: an unrecognized companyIdentifier is HTTP 200 with the same
	// empty shape a real company with zero open postings would return, not an
	// error.
	unknown, err := c.ListPostings(t.Context(), ListPostingsParams{CompanyIdentifier: MockUnknownCompany})
	require.NoError(t, err)
	assert.Equal(t, 0, unknown.TotalFound)
	assert.Empty(t, unknown.Content)

	pRes, err := c.GetPosting(t.Context(), GetPostingParams{CompanyIdentifier: "equinox", PostingId: "744000137225639"})
	require.NoError(t, err)
	got := pRes.(*Posting)
	assert.Equal(t, NewOptString("744000137225639"), got.ID)
	assert.Equal(t, NewOptString("Female Locker Room Associate, Houston"), got.Name)
	assert.True(t, got.Active.Value)
	assert.Equal(t, NewOptVisibility(VisibilityPUBLIC), got.Visibility)
	assert.Equal(t, NewOptString("https://jobs.smartrecruiters.com/Equinox/744000137225639-female-locker-room-associate-houston"), got.PostingUrl)
	assert.Equal(t, NewOptString("https://jobs.smartrecruiters.com/Equinox/744000137225639-female-locker-room-associate-houston?oga=true"), got.ApplyUrl)
	require.Len(t, got.CustomField, 5)
	// department.id is an unquoted integer on the detail endpoint — the
	// opposite shape from the same posting's list response.
	depInt, isInt := got.Department.Value.ID.Value.GetInt()
	assert.True(t, isInt)
	assert.Equal(t, 660916, depInt)
	assert.Equal(t, NewOptString("Club - Staff"), got.Department.Value.Label)
	sections := got.JobAd.Value.Sections.Value
	assert.Equal(t, NewOptString("Company Description"), sections.CompanyDescription.Value.Title)
	assert.Contains(t, sections.CompanyDescription.Value.Text.Value, "Equinox Group is a high growth collective")
	assert.Contains(t, sections.JobDescription.Value.Text.Value, "Female Locker Room Associates")
	assert.Contains(t, sections.Qualifications.Value.Text.Value, "clean and sanitary environment")
	assert.Contains(t, sections.AdditionalInformation.Value.Text.Value, "AS A MEMBER OF THE EQUINOX TEAM")

	nfRes, err := c.GetPosting(t.Context(), GetPostingParams{CompanyIdentifier: "equinox", PostingId: "000000000000"})
	require.NoError(t, err)
	nf := nfRes.(*PostingErrorResponse)
	assert.Equal(t, NewOptInt(404), nf.HttpCode)
	assert.Equal(t, NewOptString("RESOURCE_NOT_FOUND"), nf.Code)

	depts, err := c.ListDepartments(t.Context(), ListDepartmentsParams{CompanyIdentifier: "equinox"})
	require.NoError(t, err)
	assert.Equal(t, 58, depts.TotalFound)
	require.Len(t, depts.Content, 58)
	// department.id is an unquoted integer here, like the posting detail
	// endpoint and unlike the posting list endpoint.
	d0Int, isInt := depts.Content[0].ID.Value.GetInt()
	assert.True(t, isInt)
	assert.Equal(t, 899902, d0Int)
	assert.Equal(t, NewOptString("Club - Accelerator Program"), depts.Content[0].Label)
	assert.Equal(t, NewOptBool(false), depts.Content[0].Archived)
	assert.Equal(t, NewOptString("Club - Ancillary"), depts.Content[2].Label)
	// The third entry carries the optional description field.
	assert.Equal(t, NewOptString("spa, pilates, kids' club"), depts.Content[2].Description)
}
