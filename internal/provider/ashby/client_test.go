package ashby

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetJobBoard(t *testing.T) {
	ctx := t.Context()
	var wantComp bool
	// Wrap the fixture handlers with request assertions the reusable
	// NewMockServer deliberately doesn't make.
	srv := mockhttp.Server(map[string]http.HandlerFunc{
		"/posting-api/job-board/" + MockBoardName: func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			if wantComp {
				assert.Equal(t, "true", r.URL.Query().Get("includeCompensation"))
				mockhttp.WriteJSON(w, http.StatusOK, fixture("board_comp_rsp.json"))
				return
			}
			assert.Empty(t, r.URL.Query().Get("includeCompensation"))
			mockhttp.WriteJSON(w, http.StatusOK, fixture("board_rsp.json"))
		},
	})
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)

	res, err := c.GetJobBoard(ctx, GetJobBoardParams{JobBoardName: MockBoardName})
	require.NoError(t, err)
	board := res.(*JobBoardResponse)
	assert.Equal(t, "1", board.ApiVersion.Value)
	require.Len(t, board.Jobs, 5)
	job := board.Jobs[0]
	addr := job.Address.Value.PostalAddress.Value
	require.Len(t, job.SecondaryLocations, 1)
	assert.Equal(t, []any{
		NewOptString("7724fbe3-6a27-4418-9705-2dcc40751a16"),
		"Software Engineer (Agent Platform)",
		NewOptNilString("Engineering"),
		NewOptNilString("Engineering"),
		NilJobPostingEmploymentType{Value: JobPostingEmploymentTypeFullTime},
		NilJobPostingWorkplaceType{Value: JobPostingWorkplaceTypeOnSite},
		NewOptNilString("San Francisco"),
		NilBool{Value: false},
		true,
		true,
		"https://jobs.ashbyhq.com/browserbase/7724fbe3-6a27-4418-9705-2dcc40751a16",
		"https://jobs.ashbyhq.com/browserbase/7724fbe3-6a27-4418-9705-2dcc40751a16/application",
		true,
		NewOptNilString("San Francisco"),
		NewOptNilString("CA"),
		NewOptNilString("United States"),
		NewOptNilString("94104"),
		NewOptNilString("1 Post Street, Floor 15"),
		NewOptNilString("New York"),
	},
		[]any{
			job.ID,
			job.Title.Value,
			job.Department,
			job.Team,
			job.EmploymentType,
			job.WorkplaceType,
			job.Location,
			job.IsRemote,
			job.IsListed.Value,
			job.PublishedAt.Value.Equal(time.Date(2025, 8, 25, 20, 13, 34, 942_000_000, time.UTC)),
			job.JobUrl.Value,
			job.ApplyUrl.Value,
			job.DescriptionHtml.Set && job.DescriptionPlain.Set,
			addr.AddressLocality,
			addr.AddressRegion,
			addr.AddressCountry,
			addr.PostalCode,
			addr.StreetAddress,
			job.SecondaryLocations[0].Location,
		})
	for _, j := range board.Jobs {
		assert.False(t, j.Compensation.Set || j.ShouldDisplayCompensationOnJobPostings.Set)
	}

	wantComp = true
	cres, err := c.GetJobBoard(ctx, GetJobBoardParams{
		JobBoardName:        MockBoardName,
		IncludeCompensation: NewOptBool(true),
	})
	require.NoError(t, err)
	cboard := cres.(*JobBoardResponse)
	require.Len(t, cboard.Jobs, 5)
	cjob := cboard.Jobs[0]
	// Job 3 publishes no compensation ranges: the compensation object is
	// present but both summaries are null and the arrays are empty.
	comp, unpriced := cjob.Compensation.Value, cboard.Jobs[3].Compensation.Value
	require.Len(t, comp.CompensationTiers, 1)
	tier := comp.CompensationTiers[0]
	require.Len(t, tier.Components, 2)
	assert.Empty(t, unpriced.CompensationTiers)
	assert.Equal(t, []any{
		NewOptNilBool(true),
		true,
		OptNilString{Value: "$132K – $330K • Offers Equity", Set: true},
		OptNilString{Value: "$132K - $330K", Set: true},
		OptNilString{Set: true, Null: true},
		OptNilString{Set: true, Null: true},
		OptNilString{Set: true, Null: true},
		NewOptNilString("Estimated base salary $132K – $330K • Offers Equity"),
		OptNilFloat64{Value: 132000, Set: true},
		OptNilFloat64{Value: 330000, Set: true},
		NewOptNilString("USD"),
		NewOptNilString("EquityPercentage"),
		OptNilFloat64{Set: true, Null: true},
	},
		[]any{
			cjob.ShouldDisplayCompensationOnJobPostings,
			cjob.Compensation.Set,
			comp.CompensationTierSummary,
			comp.ScrapeableCompensationSalarySummary,
			unpriced.CompensationTierSummary,
			unpriced.ScrapeableCompensationSalarySummary,
			tier.Title,
			tier.TierSummary,
			tier.Components[0].MinValue,
			tier.Components[0].MaxValue,
			tier.Components[0].CurrencyCode,
			tier.Components[1].CompensationType,
			tier.Components[1].MinValue,
		})

	msrv := NewMockServer()
	t.Cleanup(msrv.Close)
	mc, err := NewClient(msrv.URL)
	require.NoError(t, err)

	// The official docs claim isRemote and workplaceType are always present but
	// many real boards null them out. A job with both null must decode instead
	// of failing the whole board (the bug that crashed `ashby --board openai
	// search`). Jobs 0-1 carry real values; jobs 2-3 null both fields.
	nres, err := mc.GetJobBoard(ctx, GetJobBoardParams{JobBoardName: MockNullsBoardName})
	require.NoError(t, err)
	nboard := nres.(*JobBoardResponse)
	require.Len(t, nboard.Jobs, 4)
	assert.Equal(t, []any{
		NilBool{Value: true},
		NilJobPostingWorkplaceType{Value: JobPostingWorkplaceTypeRemote},
		NilBool{Null: true},
		NilJobPostingWorkplaceType{Null: true},
		NilBool{Null: true},
	},
		[]any{nboard.Jobs[0].IsRemote, nboard.Jobs[0].WorkplaceType, nboard.Jobs[2].IsRemote, nboard.Jobs[2].WorkplaceType, nboard.Jobs[3].IsRemote})

	nfRes, err := mc.GetJobBoard(ctx, GetJobBoardParams{JobBoardName: "no-such-board"})
	require.NoError(t, err)
	body, err := io.ReadAll(nfRes.(*GetJobBoardNotFound))
	require.NoError(t, err)
	assert.Equal(t, "Not Found", strings.TrimSpace(string(body)))
}
