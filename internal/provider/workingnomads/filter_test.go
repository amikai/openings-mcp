package workingnomads

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFilterJobs(t *testing.T) {
	jobs := []Job{
		{ID: "a", Title: "Senior Go Engineer", Company: "Acme Corp", Category: "Development", Tags: []string{"go", "kubernetes"}, Location: "Europe, North America", Description: "Build backend services in Go."},
		{ID: "b", Title: "Product Designer", Company: "Widget Inc", Category: "Design", Tags: []string{"figma"}, Location: "Global", Description: "Design product experiences."},
		{ID: "c", Title: "Support Specialist", Company: "Acme Corp", Category: "Customer Success", Location: "Texas, Oklahoma", Description: "Help customers with billing questions."},
	}
	for _, tt := range []struct {
		name string
		opts FilterOptions
		want []string
	}{
		{"no filter", FilterOptions{}, []string{"a", "b", "c"}},
		{"keyword title", FilterOptions{Keyword: "go engineer"}, []string{"a"}},
		{"keyword description", FilterOptions{Keyword: "billing"}, []string{"c"}},
		{"keyword tags", FilterOptions{Keyword: "figma"}, []string{"b"}},
		{"category substring", FilterOptions{Category: "develop"}, []string{"a"}},
		{"category no match", FilterOptions{Category: "Marketing"}, nil},
		{"company", FilterOptions{Company: "acme"}, []string{"a", "c"}},
		{"location", FilterOptions{Location: "texas"}, []string{"c"}},
		{"AND match", FilterOptions{Company: "acme", Category: "customer"}, []string{"c"}},
		{"AND no match", FilterOptions{Company: "acme", Category: "design"}, nil},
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
