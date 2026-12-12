package weworkremotely

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFilterJobs(t *testing.T) {
	jobs := []Job{
		{ID: "a", Company: "Acme Corp", Title: "Senior Go Engineer", Category: "Back-End Programming", Region: "USA Only", State: "Texas", Skills: "Go, Kubernetes", Type: "Full-Time", Description: "Build backend services in Go."},
		{ID: "b", Company: "Widget Inc", Title: "Product Designer", Category: "Design", Region: "Anywhere in the World", Skills: "Figma", Type: "Contract", Description: "Design product experiences."},
		{ID: "c", Company: "Acme Corp", Title: "Support Specialist", Category: "Customer Support", Region: "Anywhere in the World", Country: "🇺🇸 United States of America", Type: "Full-Time", Description: "Help customers with billing questions."},
	}
	for _, tt := range []struct {
		name string
		opts FilterOptions
		want []string
	}{
		{"no filter", FilterOptions{}, []string{"a", "b", "c"}},
		{"keyword title", FilterOptions{Keyword: "go engineer"}, []string{"a"}},
		{"keyword description", FilterOptions{Keyword: "billing"}, []string{"c"}},
		{"keyword skills", FilterOptions{Keyword: "figma"}, []string{"b"}},
		{"category exact", FilterOptions{Category: "design"}, []string{"b"}},
		{"category no match", FilterOptions{Category: "Product"}, nil},
		{"company", FilterOptions{Company: "acme"}, []string{"a", "c"}},
		{"type exact", FilterOptions{Type: "contract"}, []string{"b"}},
		{"region Region", FilterOptions{Region: "usa"}, []string{"a"}},
		{"region State", FilterOptions{Region: "texas"}, []string{"a"}},
		{"region Country", FilterOptions{Region: "united states"}, []string{"c"}},
		{"AND match", FilterOptions{Company: "acme", Type: "full-time"}, []string{"a", "c"}},
		{"AND no match", FilterOptions{Company: "acme", Type: "contract"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var gotIDs []string
			for _, j := range FilterJobs(jobs, tt.opts) {
				gotIDs = append(gotIDs, j.ID)
			}
			assert.Equal(t, tt.want, gotIDs)
		})
	}
	assert.Len(t, jobs, 3)
}
