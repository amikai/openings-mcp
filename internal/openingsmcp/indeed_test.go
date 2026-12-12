package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/indeed"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testIndeedMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := indeed.NewMockServer()
	t.Cleanup(srv.Close)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterIndeed(s, indeed.NewClient(srv.URL+"/graphql", srv.Client())) })
}

func TestRegisterIndeed(t *testing.T) {
	assertRegisteredTools(t, func(s *mcp.Server) {
		RegisterIndeed(s, indeed.NewClient("https://apis.indeed.com/graphql", nil))
	}, "indeed_search_jobs", "indeed_get_job_detail")
}

func TestIndeedMCPToHTTPRequest(t *testing.T) {
	got, err := indeedMCPToHTTPRequest(&indeedSearchInput{
		Keyword:     "software engineer",
		Location:    "Taipei",
		Country:     "Taiwan",
		RadiusMiles: ptr(50),
		Cursor:      "cur1",
		JobType:     "Full-time",
		Remote:      true,
	})
	require.NoError(t, err)
	assert.Equal(t, &indeed.JobsRequest{
		Keywords:    "software engineer",
		Location:    "Taipei",
		Country:     "Taiwan",
		RadiusMiles: ptr(50),
		Cursor:      "cur1",
		JobType:     indeed.JobTypeFullTime,
		Remote:      true,
	}, got)

	minimal, err := indeedMCPToHTTPRequest(&indeedSearchInput{})
	require.NoError(t, err)
	assert.Equal(t, &indeed.JobsRequest{}, minimal)

	zeroGot, err := indeedMCPToHTTPRequest(&indeedSearchInput{RadiusMiles: ptr(0)})
	require.NoError(t, err)
	require.NotNil(t, zeroGot.RadiusMiles)
	assert.Equal(t, 0, *zeroGot.RadiusMiles)

	_, err = indeedMCPToHTTPRequest(&indeedSearchInput{JobType: "Volunteer"})
	require.ErrorContains(t, err, `invalid job_type "Volunteer"`)
}

func TestIndeedHTTPToMCPResponseAndDetail(t *testing.T) {
	assert.Equal(t, &indeedSearchOutput{
		Data: []indeedJobSummary{
			{Key: "1", Title: "t1", Company: "c1", CompanyURL: "cu1", Location: "l1", Country: "Taiwan", URL: "u1", PostedDate: "d1", JobTypes: []string{"Full-time"}, Compensation: &indeedCompensation{MinAmount: 22.5, MaxAmount: 27.5, Currency: "USD", Interval: "HOUR"}},
			{Key: "2", Title: "t2"},
		},
		NextCursor: "next1",
	}, indeedHTTPToMCPResponse(&indeed.JobsResponse{
		Jobs: []indeed.Job{
			{Key: "1", Title: "t1", Company: "c1", CompanyURL: "cu1", Location: "l1", Country: "Taiwan", JobURL: "u1", PostedDate: "d1", JobTypes: []string{"Full-time"}, Compensation: &indeed.Compensation{MinAmount: 22.5, MaxAmount: 27.5, Currency: "USD", Interval: "HOUR"}},
			{Key: "2", Title: "t2"},
		},
		NextCursor: "next1",
	}))

	assert.Equal(t, &indeedDetailOutput{
		Key:                "7",
		URL:                "u",
		Title:              "t",
		Company:            "c",
		CompanyURL:         "cu",
		Location:           &indeedLocation{Country: "Taiwan", CountryCode: "TW", State: "TPE", City: "Taipei", Formatted: "Taipei, Taiwan"},
		PostedDate:         "d",
		Description:        "desc",
		JobTypes:           []string{"Full-time"},
		Compensation:       &indeedCompensation{MinAmount: 1, MaxAmount: 2, Currency: "USD", Interval: "YEAR"},
		Source:             "src",
		DateIndexed:        "d2",
		CompanyWebsite:     "web",
		CompanyIndustry:    "ind",
		CompanyEmployees:   "10,000+",
		CompanyRevenue:     "rev",
		CompanyDescription: "cdesc",
		CompanyLogo:        "logo-url",
		CompanyAddresses:   []string{"addr1"},
		CompanyCEO:         "ceo",
		CompanyCEOPhoto:    "ceo-photo",
		CompanyBannerImage: "banner-url",
		ApplyURL:           "apply-url",
		DetailedSalary:     "detailed-salary",
		WorkSchedule:       "schedule",
	}, indeedHTTPToMCPDetail(&indeed.JobDetail{
		Key:                "7",
		Title:              "t",
		Company:            "c",
		CompanyURL:         "cu",
		Location:           indeed.Location{Country: "Taiwan", CountryCode: "TW", State: "TPE", City: "Taipei", Formatted: "Taipei, Taiwan"},
		JobURL:             "u",
		PostedDate:         "d",
		Description:        "desc",
		JobTypes:           []string{"Full-time"},
		Compensation:       &indeed.Compensation{MinAmount: 1, MaxAmount: 2, Currency: "USD", Interval: "YEAR"},
		Source:             "src",
		DateIndexed:        "d2",
		CompanyWebsite:     "web",
		CompanyIndustry:    "ind",
		CompanyEmployees:   "10,000+",
		CompanyRevenue:     "rev",
		CompanyDescription: "cdesc",
		CompanyLogo:        "logo-url",
		CompanyAddresses:   []string{"addr1"},
		CompanyCEO:         "ceo",
		CompanyCEOPhoto:    "ceo-photo",
		CompanyBannerImage: "banner-url",
		ApplyURL:           "apply-url",
		DetailedSalary:     "detailed-salary",
		WorkSchedule:       "schedule",
	}))

	assert.Nil(t, indeedLocationFromHTTP(indeed.Location{}))
}

func TestIndeedSearchJobsE2E(t *testing.T) {
	cs := testIndeedMCPClientServer(t)
	props := toolSchema(t, cs, "indeed_search_jobs")["properties"].(map[string]any)
	for _, name := range []string{"keyword", "location", "cursor"} {
		assert.Equal(t, float64(1), props[name].(map[string]any)["minLength"])
	}

	got := callTool[indeedSearchOutput](t, cs, "indeed_search_jobs", map[string]any{
		"keyword":  "software engineer",
		"location": "Taipei",
		"country":  "Taiwan",
	})
	require.Len(t, got.Data, 5)
	first := got.Data[0]
	assert.Equal(t, "9d503ca7fe211430", first.Key)
	assert.Equal(t, "Senior Staff Engineer System Application Engineering", first.Title)
	assert.Equal(t, "Infineon Technologies", first.Company)
	assert.Equal(t, "Taiwan", first.Country)
	assert.Equal(t, "https://tw.indeed.com/viewjob?jk=9d503ca7fe211430", first.URL)
	assert.NotEmpty(t, got.NextCursor)
	// Fractional Range + one-sided variants must survive end-to-end.
	assert.Equal(t, 22.5, got.Data[1].Compensation.MinAmount)
	assert.Equal(t, 27.5, got.Data[1].Compensation.MaxAmount)
	assert.Equal(t, 15.0, got.Data[2].Compensation.MinAmount)
	assert.Equal(t, 17.5, got.Data[3].Compensation.MinAmount)
	assert.Equal(t, 17.5, got.Data[3].Compensation.MaxAmount)
	assert.Equal(t, 30.0, got.Data[4].Compensation.MaxAmount)

	assert.Contains(t, callToolErr(t, cs, "indeed_search_jobs", map[string]any{"job_type": "valueNotInEnum"}), "validating /properties/job_type: enum")
}

func TestIndeedGetJobDetailE2E(t *testing.T) {
	cs := testIndeedMCPClientServer(t)
	got := callTool[indeedDetailOutput](t, cs, "indeed_get_job_detail", map[string]any{"job_key": "9d503ca7fe211430", "country": "Taiwan"})
	desc := got.Description
	got.Description = ""
	assert.Equal(t, indeedDetailOutput{
		Key:                "9d503ca7fe211430",
		URL:                "https://tw.indeed.com/viewjob?jk=9d503ca7fe211430",
		Title:              "Senior Staff Engineer System Application Engineering",
		Company:            "Infineon Technologies",
		CompanyURL:         "https://tw.indeed.com/cmp/Infineon-Technologies",
		Location:           &indeedLocation{Country: "台灣", CountryCode: "TW", State: "TPE", City: "台北市", Formatted: "台北市"},
		PostedDate:         "2026-06-04",
		JobTypes:           []string{"Permanent", "Full-time"},
		Source:             "Infineon Technologies",
		DateIndexed:        "2026-07-14",
		CompanyWebsite:     "https://www.infineon.com/",
		CompanyEmployees:   "10,000+",
		CompanyRevenue:     "more than $10B (USD)",
		CompanyDescription: "Infineon designs, develops, manufactures, and markets a broad range of semiconductors and semiconductor-based solutions, focusing on key markets in the automotive, industrial, and consumer sectors.",
		CompanyLogo:        "https://d2q79iu7y748jz.cloudfront.net/s/_squarelogo/256x256/d6d998121efc1f38f34bb1678e486bcb",
		CompanyAddresses:   []string{"Neubiberg"},
		CompanyCEO:         "Jochen Hanebeck",
		CompanyCEOPhoto:    "https://d2q79iu7y748jz.cloudfront.net/s/_ceophoto/512x512/e164f653df3541221b0c25a3f6610e5c",
		CompanyBannerImage: "https://d2q79iu7y748jz.cloudfront.net/s/_headerimage/1960x400/e9a83e0c63c4266c44c12762aed91d6c",
		ApplyURL:           "https://jobs.infineon.com/careers/job/563808971122356?utm_source=indeed&domain=infineon.com",
	}, got)
	assert.Contains(t, desc, "Your Role")

	assert.True(t, callToolResult(t, cs, "indeed_get_job_detail", map[string]any{"job_key": "9d503ca7fe211430"}).IsError)
	assert.True(t, callToolResult(t, cs, "indeed_get_job_detail", map[string]any{"job_key": indeed.MockNotFoundJobKey, "country": "Taiwan"}).IsError)
}
