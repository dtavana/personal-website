package content_test

import (
	"testing"

	rootcontent "github.com/dtavana/personal-website/content"
	"github.com/dtavana/personal-website/internal/content"
)

func TestLoadEmbeddedContent(t *testing.T) {
	p, err := content.Load(rootcontent.FS)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if p.Profile.Name == "" {
		t.Error("expected non-empty profile name")
	}
	if len(p.Profile.Socials) == 0 {
		t.Error("expected at least one social link")
	}
	if len(p.Experience) == 0 {
		t.Error("expected at least one experience entry")
	}
	if len(p.Education) == 0 {
		t.Error("expected at least one education entry")
	}
	if len(p.Projects) < 3 {
		t.Fatalf("expected at least 3 projects, got %d", len(p.Projects))
	}

	proj, ok := p.ProjectBySlug("k3s-homelab")
	if !ok {
		t.Fatal("expected to find project k3s-homelab")
	}
	if proj.Body == "" {
		t.Error("expected non-empty markdown body for k3s-homelab")
	}

	k8sProjects := p.ProjectSummaries("kubernetes", false)
	if len(k8sProjects) != 1 || k8sProjects[0].Slug != "k3s-homelab" {
		t.Errorf("expected only k3s-homelab tagged Kubernetes, got %+v", k8sProjects)
	}

	whProjects := p.ProjectSummaries("dynamodb", false)
	if len(whProjects) != 1 || whProjects[0].Slug != "webhooks-as-a-service" {
		t.Errorf("expected only webhooks-as-a-service tagged DynamoDB, got %+v", whProjects)
	}

	// Verify descending date sort.
	for i := 1; i < len(p.Projects); i++ {
		if p.Projects[i].Date > p.Projects[i-1].Date {
			t.Errorf("projects not sorted descending by date: %s before %s", p.Projects[i-1].Date, p.Projects[i].Date)
		}
	}
}
