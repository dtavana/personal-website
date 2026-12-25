import fs from "node:fs";
import path from "node:path";
import * as yaml from "js-yaml";
import { marked } from "marked";

export interface SocialLink {
  label: string;
  url: string;
  icon: string;
}

export interface Profile {
  name: string;
  role: string;
  tagline: string;
  bio: string;
  location: string;
  availability: string;
  resume_url: string;
  email: string;
  socials: SocialLink[];
}

export interface Experience {
  company: string;
  role: string;
  location: string;
  start: string;
  end: string;
  summary: string;
  highlights: string[];
  tags: string[];
}

export interface Education {
  institution: string;
  degree: string;
  field: string;
  location: string;
  start: string;
  end: string;
  highlights: string[];
}

export interface Project {
  slug: string;
  title: string;
  summary: string;
  status: string;
  featured: boolean;
  repo?: string;
  demo?: string;
  date: string;
  tags: string[];
  body: string;
  html: string;
}

export interface PortfolioData {
  profile: Profile;
  experience: Experience[];
  education: Education[];
  projects: Project[];
}

const CONTENT_DIR = path.resolve(process.cwd(), "..", "content");

function readYaml<T>(filename: string): T {
  const fullPath = path.join(CONTENT_DIR, filename);
  const raw = fs.readFileSync(fullPath, "utf8");
  return yaml.load(raw) as T;
}

function splitFrontmatter(raw: string): { frontmatter: string; body: string } {
  const normalized = raw.replace(/\r\n/g, "\n");
  if (!normalized.startsWith("---\n")) {
    throw new Error("Missing opening YAML frontmatter delimiter");
  }
  const rest = normalized.slice(4);
  const closingIdx = rest.indexOf("\n---\n");
  if (closingIdx === -1) {
    throw new Error("Missing closing YAML frontmatter delimiter");
  }
  return {
    frontmatter: rest.slice(0, closingIdx),
    body: rest.slice(closingIdx + 5).trim(),
  };
}

function loadProjects(): Project[] {
  const projectsDir = path.join(CONTENT_DIR, "projects");
  const files = fs.readdirSync(projectsDir).filter((f) => f.endsWith(".md"));

  const projects = files.map((file) => {
    const raw = fs.readFileSync(path.join(projectsDir, file), "utf8");
    const { frontmatter, body } = splitFrontmatter(raw);
    const meta = yaml.load(frontmatter) as Omit<Project, "body" | "html">;
    return {
      ...meta,
      slug: meta.slug || file.replace(/\.md$/, ""),
      body,
      html: marked.parse(body, { async: false }) as string,
    };
  });

  return projects.sort((a, b) => {
    if (a.date !== b.date) return b.date.localeCompare(a.date);
    return a.title.localeCompare(b.title);
  });
}

let cached: PortfolioData | null = null;

export function getPortfolio(): PortfolioData {
  if (!cached) {
    cached = {
      profile: readYaml<Profile>("profile.yaml"),
      experience: readYaml<Experience[]>("experience.yaml"),
      education: readYaml<Education[]>("education.yaml"),
      projects: loadProjects(),
    };
  }
  return cached;
}

export function formatPeriod(start: string, end: string): string {
  const fmt = (val: string) => {
    if (!val || val.toLowerCase() === "present") return "Present";
    const [year, month] = val.split("-");
    if (!month) return val;
    const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
    const idx = Number(month) - 1;
    return months[idx] ? `${months[idx]} ${year}` : val;
  };
  if (!start) return fmt(end);
  return `${fmt(start)} — ${fmt(end)}`;
}
