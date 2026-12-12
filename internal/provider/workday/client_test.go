package workday

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNvidia(t *testing.T) {
	srv := NewMockServer(MockNvidiaJobsRsp, MockNvidiaJobDetailRsp)
	defer srv.Close()
	c, err := NewClient(srv.URL)
	require.NoError(t, err)

	resp, err := c.SearchJobs(t.Context(), &JobsRequest{
		AppliedFacets: AppliedFacets{"jobFamilyGroup": {"0c40f6bd1d8f10ae43ffaefd46dc7e78"}},
		Limit:         20,
		SearchText:    "golang",
	})
	require.NoError(t, err)
	assert.Equal(t, NewNilInt(27), resp.Total)
	require.Len(t, resp.JobPostings, 20)
	assert.Equal(t, JobSummary{
		Title: NewOptNilString("Software Golang Kubernetes Engineer"), ExternalPath: NewOptString("/job/Israel-Tel-Aviv/Software-Golang-Kubernetes-Engineer_JR2020442"),
		LocationsText: NewOptNilString("3 Locations"), PostedOn: NewOptNilString("Posted 3 Days Ago"), BulletFields: []string{"JR2020442"},
	}, resp.JobPostings[0])
	require.Len(t, resp.Facets.Value, 4)
	assert.Equal(t, NewOptNilString("jobFamilyGroup"), resp.Facets.Value[0].FacetParameter)
	assert.Len(t, resp.Facets.Value[3].Values, 3)

	detail, err := c.GetJobDetail(t.Context(), GetJobDetailParams{
		Location: "Israel-Yokneam", TitleSlug: "Senior-Software-Golang-Kubernetes-Engineer_JR2015916",
	})
	require.NoError(t, err)
	info := detail.JobPostingInfo
	assert.Equal(t, NewNilString("Senior Software Golang Kubernetes Engineer"), info.Title)
	assert.Equal(t, NewOptNilString("Israel, Yokneam"), info.Location)
	assert.Equal(t, []string{"Israel, Raanana", "Israel, Tel Aviv"}, info.AdditionalLocations)
	assert.Equal(t, NewOptNilString("Posted 30+ Days Ago"), info.PostedOn)
	assert.Equal(t, NewOptNilString("Full time"), info.TimeType)
	assert.Equal(t, NewOptNilString("JR2015916"), info.JobReqId)
	assert.Equal(t, NewOptNilString("https://nvidia.wd5.myworkdayjobs.com/NVIDIAExternalCareerSite/job/Israel-Yokneam/Senior-Software-Golang-Kubernetes-Engineer_JR2015916"), info.ExternalUrl)
	assert.Contains(t, info.JobDescription.Value, "NVIDIA Networking")
}

// TestTrendMicro exercises a second tenant. Workday is multi-tenant and every
// company runs its own instance, so one tenant can't prove the contract is
// tenant-agnostic. Trend Micro (wd3 pod, site "External"; see
// testdata/trendmicro_*.hurl) is that second tenant.
func TestTrendMicro(t *testing.T) {
	srv := NewMockServer(MockTrendMicroJobsRsp, MockTrendMicroJobDetailRsp)
	defer srv.Close()
	c, err := NewClient(srv.URL)
	require.NoError(t, err)

	search, err := c.SearchJobs(t.Context(), &JobsRequest{AppliedFacets: AppliedFacets{}, Limit: 5, SearchText: "backend engineer"})
	require.NoError(t, err)
	assert.Equal(t, NewNilInt(42), search.Total)
	require.Len(t, search.JobPostings, 5)
	assert.Equal(t, JobSummary{
		Title: NewOptNilString("(Sr.) Backend Engineer"), ExternalPath: NewOptString("/job/Taipei/XMLNAME--Sr--Backend-Engineer_R0006260-1"),
		LocationsText: NewOptNilString("Taipei"), PostedOn: NewOptNilString("Posted 30+ Days Ago"), BulletFields: []string{"R0006260"},
	}, search.JobPostings[0])
	require.Len(t, search.Facets.Value, 4)

	loc, slug, ok := JobDetailKeyFromPath(search.JobPostings[0].ExternalPath.Value)
	require.True(t, ok)
	detail, err := c.GetJobDetail(t.Context(), GetJobDetailParams{Location: loc, TitleSlug: slug})
	require.NoError(t, err)
	info := detail.JobPostingInfo
	assert.Equal(t, NewNilString("(Sr.) Backend Engineer"), info.Title)
	assert.Equal(t, NewOptNilString("Taipei"), info.Location)
	assert.Nil(t, info.AdditionalLocations)
	assert.Equal(t, NewOptNilString("R0006260"), info.JobReqId)
	assert.Equal(t, NewOptNilString("https://trendmicro.wd3.myworkdayjobs.com/External/job/Taipei/XMLNAME--Sr--Backend-Engineer_R0006260-1"), info.ExternalUrl)
	assert.Contains(t, info.JobDescription.Value, "Trend Micro Vision One")
}
