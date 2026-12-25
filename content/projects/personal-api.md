---
slug: personal-api
title: "Personal Website & API"
summary: "Single-container Go (chi + Huma v2) and Astro portfolio with dual public/internal API listeners and OpenAPI 3.1 docs."
status: "Active"
featured: true
repo: "https://github.com/dtavana/personal-website"
demo: "https://dtavana.dev/api/docs"
date: "2026-12-25"
tags:
  - "Go"
  - "Astro"
  - "OpenAPI"
  - "Tailwind"
---

## Overview

A fast, maintainable single-binary service hosting my portfolio and extensible personal API. Astro compiles static HTML/CSS from Git-backed YAML and Markdown files, while Go embeds the build output via `go:embed` and exposes structured data over a dedicated internal listener.

## Design Goals

- **Zero drift**: Portfolio pages and internal JSON API endpoints read from the exact same `content/` directory.
- **Defense in depth**: Public traffic (`:8080`) serves the static site, `/api/v1/health`, and public OpenAPI docs; internal routes (`:8081`) live under `/internal/api/v1/*` behind constant-time Bearer auth and Kubernetes `NetworkPolicy` isolation.
- **Ready to grow**: Huma v2 generates OpenAPI 3.1 specs and interactive Scalar docs (`/api/docs`), with a `Store` interface ready to plug into CloudNativePG Postgres later.
