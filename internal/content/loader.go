package content

import (
	"bytes"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Load parses profile, experience, education, and project Markdown files from fsys.
func Load(fsys fs.FS) (*Portfolio, error) {
	var profile Profile
	if err := readYAML(fsys, "profile.yaml", &profile); err != nil {
		return nil, fmt.Errorf("load profile: %w", err)
	}

	var experience []Experience
	if err := readYAML(fsys, "experience.yaml", &experience); err != nil {
		return nil, fmt.Errorf("load experience: %w", err)
	}

	var education []Education
	if err := readYAML(fsys, "education.yaml", &education); err != nil {
		return nil, fmt.Errorf("load education: %w", err)
	}

	projects, err := loadProjects(fsys, "projects")
	if err != nil {
		return nil, fmt.Errorf("load projects: %w", err)
	}

	return &Portfolio{
		Profile:    profile,
		Experience: experience,
		Education:  education,
		Projects:   projects,
	}, nil
}

// ProjectSummaries strips Markdown bodies for list responses.
func (p *Portfolio) ProjectSummaries(tag string, featuredOnly bool) []ProjectSummary {
	out := make([]ProjectSummary, 0, len(p.Projects))
	tagFilter := strings.ToLower(strings.TrimSpace(tag))

	for _, proj := range p.Projects {
		if featuredOnly && !proj.Featured {
			continue
		}
		if tagFilter != "" && !hasTag(proj.Tags, tagFilter) {
			continue
		}
		out = append(out, proj.ProjectSummary)
	}
	return out
}

// ProjectBySlug returns a full project by its slug, if present.
func (p *Portfolio) ProjectBySlug(slug string) (Project, bool) {
	for _, proj := range p.Projects {
		if proj.Slug == slug {
			return proj, true
		}
	}
	return Project{}, false
}

func hasTag(tags []string, targetLower string) bool {
	for _, t := range tags {
		if strings.ToLower(t) == targetLower {
			return true
		}
	}
	return false
}

func readYAML(fsys fs.FS, name string, dst any) error {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(data, dst)
}

func loadProjects(fsys fs.FS, dir string) ([]Project, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}

	projects := make([]Project, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
			continue
		}

		path := dir + "/" + entry.Name()
		raw, err := fs.ReadFile(fsys, path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}

		frontmatter, body, err := splitFrontmatter(raw)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}

		var meta ProjectSummary
		if err := yaml.Unmarshal(frontmatter, &meta); err != nil {
			return nil, fmt.Errorf("unmarshal frontmatter in %s: %w", path, err)
		}
		if meta.Slug == "" {
			meta.Slug = strings.TrimSuffix(entry.Name(), ".md")
		}

		projects = append(projects, Project{
			ProjectSummary: meta,
			Body:           strings.TrimSpace(string(body)),
		})
	}

	sort.Slice(projects, func(i, j int) bool {
		if projects[i].Date != projects[j].Date {
			return projects[i].Date > projects[j].Date
		}
		return projects[i].Title < projects[j].Title
	})

	return projects, nil
}

func splitFrontmatter(raw []byte) ([]byte, []byte, error) {
	normalized := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	const delim = "---\n"

	if !bytes.HasPrefix(normalized, []byte(delim)) {
		return nil, nil, fmt.Errorf("missing opening YAML frontmatter delimiter")
	}

	rest := normalized[len(delim):]
	idx := bytes.Index(rest, []byte("\n---\n"))
	if idx == -1 {
		if bytes.HasSuffix(rest, []byte("\n---")) {
			return rest[:len(rest)-4], nil, nil
		}
		return nil, nil, fmt.Errorf("missing closing YAML frontmatter delimiter")
	}

	return rest[:idx], rest[idx+5:], nil
}
