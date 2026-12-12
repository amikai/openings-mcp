package lever

import (
	"errors"
	"net/http"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertDemoPosting(t *testing.T, p Posting) {
	t.Helper()
	require.Len(t, p.Lists, 2)
	assert.Equal(t, "33538a2f-d27d-4a96-8f05-fa4b0e4d940e", p.ID)
	assert.Equal(t, NewNilString("AbelsonTaylor Writer"), p.Text)
	assert.Equal(t, NewOptPostingCategories(PostingCategories{Location: NewOptNilString("Arlington, TX"), Commitment: NewOptNilString("Regular Full Time (Salary)"), Team: NewOptNilString("Professional Services"), Department: NewOptNilString("Customer Success"), AllLocations: []string{"Arlington, TX"}}), p.Categories)
	assert.Equal(t, NewOptNilString("US"), p.Country)
	assert.Equal(t, NewOptNilInt64(1553186035299), p.CreatedAt)
	assert.Equal(t, NewOptNilString("hybrid"), p.WorkplaceType)
	assert.Equal(t, NewOptNilString("<div>this job is AMAAAAAAAAAAAAZING!</div>"), p.DescriptionBody)
	assert.Equal(t, NewOptNilString("this job is AMAAAAAAAAAAAAZING!\n"), p.DescriptionBodyPlain)
	assert.Equal(t, NewNilString("Qualifications"), p.Lists[0].Text)
	assert.Equal(t, NewOptNilString("https://jobs.lever.co/leverdemo/33538a2f-d27d-4a96-8f05-fa4b0e4d940e"), p.HostedUrl)
	assert.Equal(t, NewOptNilString("https://jobs.lever.co/leverdemo/33538a2f-d27d-4a96-8f05-fa4b0e4d940e/apply"), p.ApplyUrl)
	for _, pair := range [][2]string{
		{p.Opening.Or(""), "Demo Job Listing"}, {p.OpeningPlain.Or(""), "Demo Job Listing"},
		{p.Description.Or(""), "AMAAAAAAAAAAAAZING!"}, {p.DescriptionPlain.Or(""), "AMAAAAAAAAAAAAZING!"},
		{p.Lists[1].Content.Or(""), "work VERY hard"},
		{p.Additional.Or(""), "equal opportunity employer"}, {p.AdditionalPlain.Or(""), "equal opportunity employer"},
	} {
		assert.Contains(t, pair[0], pair[1])
	}
}

func TestPostings(t *testing.T) {
	ctx := t.Context()
	// The server makes per-request assertions on the exact query encoding the
	// generated client produces.
	srv := mockhttp.Server(map[string]http.HandlerFunc{
		"/v0/postings/{site}": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "leverdemo", r.PathValue("site"))
			assert.Equal(t, "json", q.Get("mode"))
			assert.Equal(t, "0", q.Get("skip"))
			assert.Equal(t, "3", q.Get("limit"))
			assert.Equal(t, []string{"Arlington, TX", "New York, NY"}, q["location"])
			assert.Equal(t, []string{"Customer Success"}, q["department"])
			mockhttp.WriteJSON(w, http.StatusOK, fixture("postings_rsp.json"))
		},
		"/v0/postings/{site}/{postingId}": func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, []string{http.MethodGet, "leverdemo", "33538a2f-d27d-4a96-8f05-fa4b0e4d940e"}, []string{r.Method, r.PathValue("site"), r.PathValue("postingId")})
			mockhttp.WriteJSON(w, http.StatusOK, fixture("posting_detail_rsp.json"))
		},
	})
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)

	list, err := c.ListPostings(ctx, ListPostingsParams{Site: "leverdemo", Mode: ListPostingsModeJSON, Skip: NewOptInt(0), Limit: NewOptInt(3), Location: []string{"Arlington, TX", "New York, NY"}, Department: []string{"Customer Success"}})
	require.NoError(t, err)
	require.Len(t, list, 3)
	assertDemoPosting(t, list[0])

	detail, err := c.GetPosting(ctx, GetPostingParams{Site: "leverdemo", PostingId: "33538a2f-d27d-4a96-8f05-fa4b0e4d940e"})
	require.NoError(t, err)
	assertDemoPosting(t, *detail)

	msrv := NewMockServer()
	t.Cleanup(msrv.Close)
	mc, err := NewClient(msrv.URL, WithClient(msrv.Client()))
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"list", func() error {
			_, err := mc.ListPostings(ctx, ListPostingsParams{Site: MockNotFoundSite, Mode: ListPostingsModeJSON})
			return err
		}},
		{"get", func() error {
			_, err := mc.GetPosting(ctx, GetPostingParams{Site: "leverdemo", PostingId: MockNotFoundPostingID})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ue, ok := errors.AsType[*ErrorResponseStatusCode](tc.call())
			require.True(t, ok)
			assert.Equal(t, &ErrorResponseStatusCode{StatusCode: 404, Response: ErrorResponse{Ok: NewNilBool(false), Error: NewNilString("Document not found")}}, ue)
		})
	}
}
