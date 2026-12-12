package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/amazon"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testAmazonMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := amazon.NewMockServer()
	t.Cleanup(srv.Close)
	c, err := amazon.NewClient(srv.URL, amazon.WithClient(srv.Client()))
	require.NoError(t, err)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterAmazon(s, c) })
}

func TestRegisterAmazon(t *testing.T) {
	c, err := amazon.NewClient("https://www.amazon.jobs")
	require.NoError(t, err)
	assertRegisteredTools(t, func(s *mcp.Server) { RegisterAmazon(s, c) }, "amazon_search_jobs", "amazon_get_job_detail")
}

func TestAmazonSearchJobsE2E(t *testing.T) {
	cs := testAmazonMCPClientServer(t)
	props := toolSchema(t, cs, "amazon_search_jobs")["properties"].(map[string]any)
	assert.Equal(t, "^[A-Z]{3}$", props["country"].(map[string]any)["pattern"])
	assert.Equal(t, float64(100), props["limit"].(map[string]any)["maximum"])
	assert.Equal(t, "relevant", props["sort"].(map[string]any)["default"])

	out := callTool[amazonSearchOutput](t, cs, "amazon_search_jobs", map[string]any{
		"keyword": "software engineer",
		"country": "TWN",
		"limit":   2,
	})
	require.Len(t, out.Data, 2)
	assert.Equal(t, 11, out.Total)
	assert.Equal(t, "3164253", out.Data[0].ID)
	assert.Equal(t, "TWN", out.Data[0].CountryCode)
	assert.Contains(t, out.Data[0].URL, "/en/jobs/3164253/")
}

func TestAmazonGetJobDetailE2E(t *testing.T) {
	out := callTool[amazonDetailOutput](t, testAmazonMCPClientServer(t), "amazon_get_job_detail", map[string]any{"job_id": "3164253"})
	assert.Equal(t, "3164253", out.ID)
	assert.Equal(t, "Software Dev Engineer, eero", out.Title)
	assert.NotEmpty(t, out.Description)
	assert.NotContains(t, out.Description, "<br")
	assert.NotEmpty(t, out.BasicQualifications)
	assert.NotEmpty(t, out.PreferredQualifications)
}

func TestAmazonGetJobDetailNotFound(t *testing.T) {
	msg := callToolErr(t, testAmazonMCPClientServer(t), "amazon_get_job_detail", map[string]any{"job_id": "9999999999"})
	assert.Contains(t, msg, "job not found")
}

func TestAmazonMCPToSearchRequestRejectsCountry(t *testing.T) {
	for _, bad := range []string{"tw", "12A"} {
		_, err := amazonMCPToSearchRequest(&amazonSearchInput{Country: bad})
		assert.ErrorContains(t, err, "expected an uppercase ISO-3 code")
	}
}
