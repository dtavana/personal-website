# Personal Website — Agent Rules & Conventions

## Version Control
- Use **Jujutsu (`jj`)** exclusively for version control in this repository. Load the `jj-sensei` `wisdom` skill before running version-control commands.

## Architecture
- **Single-container, single-binary**: One Go binary (`cmd/server`) embeds both the static Astro build (`web/dist` via `web/embed.go`) and the Git-backed portfolio content (`content/` via `content/embed.go`).
- **Dual-listener API split**:
  - Public listener (`PORT`, default `8080`): static Astro site, `GET /api/v1/health`, public OpenAPI docs (`/api/docs`, `/api/openapi.json`), and future public API endpoints under `/api/v1/*`.
  - Internal listener (`INTERNAL_PORT`, default `8081`): cluster-internal / `nginx-internal` only. Exposes structured portfolio routes (`/internal/api/v1/profile`, `/internal/api/v1/experience`, `/internal/api/v1/education`, `/internal/api/v1/projects`, `/internal/api/v1/projects/{slug}`), `/internal/api/v1/health`, and internal OpenAPI docs (`/internal/api/docs`, `/internal/api/openapi.json`).
  - **Defense-in-depth auth & network isolation**: Every route on `:8081` is wrapped with constant-time `internal/middleware.BearerAuth(INTERNAL_API_TOKEN)` and fails closed (`401`) if `INTERNAL_API_TOKEN` is unset. In k3s (Phase 4), `:8081` is exposed only via a separate internal `Service` + `nginx-internal` Ingress (`personal-website.internal.dtavana.dev`), protected by a `NetworkPolicy`, with `INTERNAL_API_TOKEN` stored in `secret.sops.yaml`.
- **Shared content source of truth**: `content/profile.yaml`, `content/experience.yaml`, `content/education.yaml`, and `content/projects/*.md` drive both the Astro static site and the internal Go API. Never duplicate portfolio copy inside component files.

## Backend Conventions (Go)
- Go 1.22+ with `github.com/go-chi/chi/v5` and `github.com/danielgtaylor/huma/v2` (`humachi`).
- Public API routes live under `/api/v1/*`; internal-only routes live under `/internal/api/v1/*`. All use typed request/response structs and Huma `doc` tags.
- OpenAPI 3.1 schema and interactive Scalar docs are served separately on each listener (`/api/docs` + `/api/openapi.json` publicly, `/internal/api/docs` + `/internal/api/openapi.json` internally).
- Structured logging via `log/slog`.
- Future private/write routes should be protected with `internal/middleware.BearerAuth` (`API_AUTH_TOKEN`).
- Future CloudNativePG Postgres persistence belongs behind `internal/store.Store` (`DATABASE_URL`).

## Frontend Conventions (Astro + Tailwind v4 + shadcn/ui)
- Use Node 22 LTS (via `nvm`).
- Astro 5 with `@tailwindcss/vite` (Tailwind CSS v4) and `@astrojs/react` islands only for interactive widgets.
- shadcn/ui component primitives live in `web/src/components/ui/` — keep them owned and clean.
- Static build output (`web/dist`) must be rebuilt before compiling the final Go binary (`make build`).

## Common Commands
- `make test` — run Go unit/API tests with `-race`
- `make build-web` — build the Astro site into `web/dist`
- `make build` — build `web/dist` and compile `bin/personal-website`
- `make run` — build and run the single binary on `:8080`
- `make dev-api` — run the Go API server on `:8080`
- `make dev-web` — run the Astro dev server
