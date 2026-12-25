package content

// Portfolio aggregates all Git-backed portfolio data loaded from content/.
type Portfolio struct {
	Profile    Profile      `json:"profile"`
	Experience []Experience `json:"experience"`
	Education  []Education  `json:"education"`
	Projects   []Project    `json:"projects"`
}

// SocialLink represents an external profile or contact link.
type SocialLink struct {
	Label string `yaml:"label" json:"label" doc:"Display label for the link"`
	URL   string `yaml:"url" json:"url" doc:"Target URL"`
	Icon  string `yaml:"icon" json:"icon" doc:"Icon identifier (e.g. github, linkedin, mail)"`
}

// Profile holds top-level biographical and contact information.
type Profile struct {
	Name         string       `yaml:"name" json:"name" doc:"Full name"`
	Role         string       `yaml:"role" json:"role" doc:"Primary role or title"`
	Tagline      string       `yaml:"tagline" json:"tagline" doc:"Short value proposition"`
	Bio          string       `yaml:"bio" json:"bio" doc:"Short biography paragraph"`
	Location     string       `yaml:"location" json:"location" doc:"Current location"`
	Availability string       `yaml:"availability" json:"availability" doc:"Current availability status"`
	ResumeURL    string       `yaml:"resume_url" json:"resume_url" doc:"Link to resume document"`
	Email        string       `yaml:"email" json:"email" doc:"Contact email address"`
	Socials      []SocialLink `yaml:"socials" json:"socials" doc:"Social and contact links"`
}

// Experience describes a work history entry.
type Experience struct {
	Company    string   `yaml:"company" json:"company" doc:"Company or organization name"`
	Role       string   `yaml:"role" json:"role" doc:"Job title"`
	Location   string   `yaml:"location" json:"location" doc:"Work location or Remote"`
	Start      string   `yaml:"start" json:"start" doc:"Start month (YYYY-MM)"`
	End        string   `yaml:"end" json:"end" doc:"End month (YYYY-MM) or Present"`
	Summary    string   `yaml:"summary" json:"summary" doc:"One-sentence role summary"`
	Highlights []string `yaml:"highlights" json:"highlights" doc:"Key accomplishments"`
	Tags       []string `yaml:"tags" json:"tags" doc:"Primary technologies used"`
}

// Education describes an academic degree or program.
type Education struct {
	Institution string   `yaml:"institution" json:"institution" doc:"School or university name"`
	Degree      string   `yaml:"degree" json:"degree" doc:"Degree earned"`
	Field       string   `yaml:"field" json:"field" doc:"Field of study"`
	Location    string   `yaml:"location" json:"location" doc:"Campus location"`
	Start       string   `yaml:"start" json:"start" doc:"Start month (YYYY-MM)"`
	End         string   `yaml:"end" json:"end" doc:"End month (YYYY-MM)"`
	Highlights  []string `yaml:"highlights" json:"highlights" doc:"Relevant coursework or honors"`
}

// ProjectSummary contains project metadata without the full Markdown body.
type ProjectSummary struct {
	Slug     string   `yaml:"slug" json:"slug" doc:"URL-safe unique identifier"`
	Title    string   `yaml:"title" json:"title" doc:"Project title"`
	Summary  string   `yaml:"summary" json:"summary" doc:"Short one-sentence description"`
	Status   string   `yaml:"status" json:"status" doc:"Project status (Active, In Progress, Archived)"`
	Featured bool     `yaml:"featured" json:"featured" doc:"Whether to feature the project on the home page"`
	Repo     string   `yaml:"repo" json:"repo,omitempty" doc:"Source code repository URL"`
	Demo     string   `yaml:"demo" json:"demo,omitempty" doc:"Live demo URL"`
	Date     string   `yaml:"date" json:"date" doc:"Project date (YYYY-MM-DD)"`
	Tags     []string `yaml:"tags" json:"tags" doc:"Technology and topic tags"`
}

// Project combines project metadata with its full Markdown writeup.
type Project struct {
	ProjectSummary `yaml:",inline"`
	Body           string `yaml:"-" json:"body" doc:"Markdown content body"`
}
