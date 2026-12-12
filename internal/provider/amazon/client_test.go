package amazon

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAmazon(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)
	ctx := t.Context()

	res, err := c.Search(ctx, SearchRequest{Query: "software engineer", Sort: SearchJobsSortRelevant, Limit: 2})
	require.NoError(t, err)
	require.Len(t, res.Jobs, 2)
	assert.Equal(t, 1986, res.Total)
	assert.Equal(t, "10386857", res.Jobs[0].IDIcims)
	assert.Equal(t, "Software Engineer", res.Jobs[0].Title)
	assert.Equal(t, "AU, NSW, Sydney", res.Jobs[0].Location)
	assert.Equal(t, "https://account.amazon.com/jobs/10386857/apply", res.Jobs[0].URLNextStep.String())

	job, err := c.JobDetail(ctx, "3164253")
	require.NoError(t, err)
	assert.Equal(t, "Software Dev Engineer, eero", job.Title)
	assert.Equal(t, "/en/jobs/3164253/software-dev-engineer-eero", job.JobPath)
	for _, s := range []string{job.Description, job.BasicQualifications, job.PreferredQualifications} {
		assert.NotEmpty(t, s)
	}
	_, err = c.JobDetail(ctx, "9999999999")
	assert.ErrorIs(t, err, ErrJobNotFound)
	_, err = c.Search(ctx, SearchRequest{Query: "soft-error"})
	assert.ErrorContains(t, err, "upstream rejected request: result limit cannot be greater than 100")

	encSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for k, want := range map[string][]string{
			"normalized_country_code[]": {"TWN"},
			"normalized_city_name[]":    {"Taipei City"},
			"category[]":                {"Software Development"},
			"business_category[]":       {"alexa-and-amazon-devices"},
			"schedule_type_id[]":        {"Full-Time"},
			"sort":                      {"recent"},
			"offset":                    {"20"},
			"result_limit":              {"2"},
		} {
			assert.Equal(t, want, q[k])
		}
		mockhttp.WriteJSONUTF8(w, http.StatusOK, td("jobs_filtered_rsp.json"))
	}))
	t.Cleanup(encSrv.Close)
	ec, err := NewClient(encSrv.URL, WithClient(encSrv.Client()))
	require.NoError(t, err)
	fres, err := ec.Search(ctx, SearchRequest{
		Query:              "software engineer",
		Countries:          []string{"TWN"},
		Cities:             []string{"Taipei City"},
		JobCategories:      []string{"Software Development"},
		BusinessCategories: []string{"alexa-and-amazon-devices"},
		ScheduleTypes:      []string{"Full-Time"},
		Sort:               SearchJobsSortRecent,
		Offset:             20,
		Limit:              2,
	})
	require.NoError(t, err)
	require.NotEmpty(t, fres.Jobs)
	assert.Equal(t, "TWN", fres.Jobs[0].CountryCode)

	for _, tc := range []struct {
		req  SearchRequest
		want string
	}{
		{SearchRequest{Offset: -1}, "offset must be at least 0"},
		{SearchRequest{Limit: -1}, "limit must be between 1 and 100"},
		{SearchRequest{Limit: 101}, "limit must be between 1 and 100"},
		{SearchRequest{Sort: "invalid"}, `invalid sort "invalid"`},
	} {
		_, err := c.Search(ctx, tc.req)
		assert.ErrorContains(t, err, tc.want)
	}
	for _, id := range []string{"", "abc", "12/34"} {
		_, err := c.JobDetail(ctx, id)
		assert.ErrorContains(t, err, "invalid job id")
	}
	assert.Equal(t, "https://www.amazon.jobs/en/jobs/3164253/software-dev-engineer-eero", JobURL("/en/jobs/3164253/software-dev-engineer-eero"))
	assert.Empty(t, JobURL(""))
	assert.Empty(t, JobURL("en/jobs/3164253/software-dev-engineer-eero"))
}
