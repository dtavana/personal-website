package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/dtavana/personal-website/internal/content"
)

type ProfileOutput struct {
	Body content.Profile
}

type ExperienceOutput struct {
	Body []content.Experience
}

type EducationOutput struct {
	Body []content.Education
}

type ListProjectsInput struct {
	Tag      string `query:"tag" required:"false" doc:"Filter projects by tag (case-insensitive)"`
	Featured bool   `query:"featured" required:"false" doc:"If true, return only featured projects"`
}

type ListProjectsOutput struct {
	Body []content.ProjectSummary
}

type GetProjectInput struct {
	Slug string `path:"slug" doc:"Unique project slug"`
}

type GetProjectOutput struct {
	Body content.Project
}

func (s *Server) registerPortfolioRoutes(api huma.API, prefix string) {
	huma.Register(api, huma.Operation{
		OperationID: "get-profile",
		Method:      http.MethodGet,
		Path:        prefix + "/profile",
		Summary:     "Get portfolio profile",
		Tags:        []string{"Portfolio"},
	}, func(_ context.Context, _ *struct{}) (*ProfileOutput, error) {
		return &ProfileOutput{Body: s.portfolio.Profile}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-experience",
		Method:      http.MethodGet,
		Path:        prefix + "/experience",
		Summary:     "List work experience",
		Tags:        []string{"Portfolio"},
	}, func(_ context.Context, _ *struct{}) (*ExperienceOutput, error) {
		return &ExperienceOutput{Body: s.portfolio.Experience}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-education",
		Method:      http.MethodGet,
		Path:        prefix + "/education",
		Summary:     "List education",
		Tags:        []string{"Portfolio"},
	}, func(_ context.Context, _ *struct{}) (*EducationOutput, error) {
		return &EducationOutput{Body: s.portfolio.Education}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-projects",
		Method:      http.MethodGet,
		Path:        prefix + "/projects",
		Summary:     "List projects",
		Tags:        []string{"Portfolio"},
	}, func(_ context.Context, input *ListProjectsInput) (*ListProjectsOutput, error) {
		items := s.portfolio.ProjectSummaries(input.Tag, input.Featured)
		return &ListProjectsOutput{Body: items}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-project",
		Method:      http.MethodGet,
		Path:        prefix + "/projects/{slug}",
		Summary:     "Get project by slug",
		Tags:        []string{"Portfolio"},
	}, func(_ context.Context, input *GetProjectInput) (*GetProjectOutput, error) {
		proj, ok := s.portfolio.ProjectBySlug(input.Slug)
		if !ok {
			return nil, huma.Error404NotFound("project not found")
		}
		return &GetProjectOutput{Body: proj}, nil
	})
}
