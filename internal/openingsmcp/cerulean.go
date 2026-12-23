package openingsmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/cerulean"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ceruleanSearchInput struct {
	Query          string `json:"query,omitempty" jsonschema:"Free-text keywords in the listing."`
	Brand          string `json:"brand,omitempty" jsonschema:"Hiring brand name or slug."`
	Location       string `json:"location,omitempty" jsonschema:"City, region or country (e.g. Paris)."`
	Country        string `json:"country,omitempty" jsonschema:"Country name or ISO code."`
	EmploymentType string `json:"employment_type,omitempty" jsonschema:"Accepted employment-type slugs include full-time, part-time, contract, temporary, seasonal, internship, volunteer, per-diem, other."`
	SeniorityLevel string `json:"seniority_level,omitempty" jsonschema:"Accepted seniority-level slugs include intern, entry-level, junior, mid-level, senior, lead, supervisor, manager, director, executive."`
	Industry       string `json:"industry,omitempty" jsonschema:"Accepted industry slugs include fashion-apparel-leather, watches-horology, high-jewelry, perfumes-cosmetics-beauty, eyewear-vision-care, wines-spirits-gastronomy, luxury-hospitality-travel, selective-retailing, luxury-real-estate, yachting-aviation-mobility, pre-owned-vintage-luxury, media-art-culture, luxury-automotive, luxury-furniture-homewares, high-end-audio-electronics, premium-sporting-equipment, photography-optics."`
	Department     string `json:"department,omitempty" jsonschema:"Accepted department slugs include retail-operations, wholesale-b2b, merchandising-buying, ecommerce-digital, clienteling-crm, creative-design, research-innovation, visual-merchandising-architecture, heritage-archives, manufacturing-artisanal, supply-chain-logistics, culinary-food-production, food-beverage-service, front-office-guest-experience, housekeeping-cleaning, spa-wellness, engineering-facilities, real-estate-asset-management, corporate-affairs-csr, human-resources, finance-accounting, it-technology, medical-clinical, legal-compliance, executive-management, other."`
	Slug           string `json:"slug,omitempty" jsonschema:"Exact listing slug. Can be combined with other filters."`
	Similar        string `json:"similar,omitempty" jsonschema:"Find roles similar to this listing slug. Similarity searches across brands."`
	Site           string `json:"site,omitempty" jsonschema:"Language edition, e.g. fr-fr. Use country to restrict geography."`
	Limit          *int32 `json:"limit,omitempty" jsonschema:"Results per call, 1 to 48 (default 12)."`
	Offset         *int32 `json:"offset,omitempty" jsonschema:"Results to skip, 0 to 10000 (default 0)."`
}

type ceruleanDetailInput struct {
	Slug string `json:"slug" jsonschema:"The slug returned by cerulean_search_jobs."`
	Site string `json:"site,omitempty" jsonschema:"Language edition used for the search, e.g. fr-fr."`
}

func (in ceruleanSearchInput) params() (cerulean.SearchJobsParams, error) {
	p := cerulean.SearchJobsParams{
		Query:          cerulean.OptionalString(in.Query),
		Brand:          cerulean.OptionalString(in.Brand),
		Location:       cerulean.OptionalString(in.Location),
		Country:        cerulean.OptionalString(in.Country),
		EmploymentType: cerulean.OptionalString(in.EmploymentType),
		SeniorityLevel: cerulean.OptionalString(in.SeniorityLevel),
		Industry:       cerulean.OptionalString(in.Industry),
		Department:     cerulean.OptionalString(in.Department),
		Similar:        cerulean.OptionalString(in.Similar),
		Slug:           cerulean.OptionalString(in.Slug),
		Site:           cerulean.OptionalString(in.Site),
	}
	if in.Limit != nil {
		if *in.Limit < 1 || *in.Limit > 48 {
			return p, fmt.Errorf("limit must be between 1 and 48")
		}
		p.Limit.SetTo(*in.Limit)
	}
	if in.Offset != nil {
		if *in.Offset < 0 || *in.Offset > 10000 {
			return p, fmt.Errorf("offset must be between 0 and 10000")
		}
		p.Offset.SetTo(*in.Offset)
	}
	return p, nil
}

type ceruleanJobCard struct {
	Slug         string            `json:"slug" jsonschema:"Pass this to cerulean_get_job_detail."`
	Title        string            `json:"title"`
	URL          string            `json:"url" jsonschema:"Link to this URL and credit Cerulean when displaying the listing."`
	LocalizedURL string            `json:"localizedUrl,omitempty"`
	PaintingURL  string            `json:"paintingUrl,omitempty"`
	Paintings    map[string]string `json:"paintings,omitempty" jsonschema:"Illustration URLs by size."`
	Lang         string            `json:"lang,omitempty"`
	Brand        struct {
		Slug    string `json:"slug"`
		Name    string `json:"name"`
		URL     string `json:"url"`
		LogoURL string `json:"logoUrl,omitempty"`
	} `json:"brand"`
	City           string `json:"city"`
	Region         string `json:"region"`
	Country        string `json:"country"`
	EmploymentType string `json:"employmentType"`
	SeniorityLevel string `json:"seniorityLevel"`
	Industry       string `json:"industry"`
	Department     string `json:"department"`
	DatePosted     string `json:"datePosted,omitempty"`
	Summary        string `json:"summary,omitempty"`
	Description    string `json:"description,omitempty"`
	Pay            string `json:"pay,omitempty"`
}

type ceruleanWarning struct {
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	Parameter   string   `json:"parameter,omitempty"`
	Suggestions []string `json:"suggestions,omitempty"`
}

type ceruleanSearchOutput struct {
	Source       string            `json:"source"`
	Results      []ceruleanJobCard `json:"results"`
	Total        int64             `json:"total"`
	HasMore      bool              `json:"hasMore"`
	Limit        int32             `json:"limit"`
	Offset       int32             `json:"offset"`
	IndexBuiltAt string            `json:"indexBuiltAt,omitempty"`
	Warnings     []ceruleanWarning `json:"warnings,omitempty"`
}

type ceruleanDetailOutput struct {
	Source           string          `json:"source"`
	Job              ceruleanJobCard `json:"job"`
	Status           string          `json:"status" jsonschema:"open or closed."`
	CanApply         bool            `json:"canApply"`
	ClosedAt         string          `json:"closedAt,omitempty"`
	Description      string          `json:"description,omitempty"`
	Responsibilities []string        `json:"responsibilities,omitempty"`
	Qualifications   []string        `json:"qualifications,omitempty"`
	Experience       string          `json:"experience,omitempty"`
	Education        string          `json:"education,omitempty"`
	Benefits         string          `json:"benefits,omitempty"`
	Skills           []string        `json:"skills,omitempty"`
	Languages        []string        `json:"languages,omitempty"`
	Compensation     *struct {
		Min      *float64 `json:"min,omitempty"`
		Max      *float64 `json:"max,omitempty"`
		Currency string   `json:"currency,omitempty"`
		Period   string   `json:"period,omitempty"`
		Text     string   `json:"text,omitempty"`
	} `json:"compensation,omitempty"`
	EmployerOverview string            `json:"employerOverview,omitempty"`
	Culture          string            `json:"culture,omitempty"`
	Address          string            `json:"address,omitempty"`
	Warnings         []ceruleanWarning `json:"warnings,omitempty"`
}

// Project the API's wire fields into the MCP schema. ogen's Go structs wrap
// missing values and URLs in types that have a different JSON representation.
func ceruleanResult[T any](response json.Marshaler, out *T) (*mcp.CallToolResult, *T, error) {
	data, err := response.MarshalJSON()
	if err != nil {
		return errorResult(err), nil, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errorResult(err), nil, nil
	}
	return nil, out, nil
}

func RegisterCerulean(server *mcp.Server, client *cerulean.Client) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "cerulean_search_jobs",
		Description: "Search Cerulean for open luxury-industry jobs across employers. Credit Cerulean and link each listing to its url.",
		Annotations: &mcp.ToolAnnotations{Title: "Search Cerulean jobs", ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ceruleanSearchInput) (*mcp.CallToolResult, *ceruleanSearchOutput, error) {
		p, err := in.params()
		if err != nil {
			return errorResult(err), nil, nil
		}
		res, err := client.SearchJobs(ctx, p)
		if err != nil {
			return errorResult(cerulean.APIError(err)), nil, nil
		}
		return ceruleanResult(res, &ceruleanSearchOutput{Source: "Cerulean"})
	})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "cerulean_get_job_detail",
		Description: "Read the full Cerulean listing by slug, including its open or closed status. Credit Cerulean and link to job.url.",
		Annotations: &mcp.ToolAnnotations{Title: "Get Cerulean job details", ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ceruleanDetailInput) (*mcp.CallToolResult, *ceruleanDetailOutput, error) {
		if strings.TrimSpace(in.Slug) == "" {
			return errorResult(fmt.Errorf("slug is required (use a slug from cerulean_search_jobs)")), nil, nil
		}
		res, err := client.GetJob(ctx, cerulean.GetJobParams{Slug: in.Slug, Site: cerulean.OptionalString(in.Site)})
		if err != nil {
			return errorResult(cerulean.APIError(err)), nil, nil
		}
		return ceruleanResult(res, &ceruleanDetailOutput{Source: "Cerulean"})
	})
}
