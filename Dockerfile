# syntax=docker/dockerfile:1

FROM node:22-alpine AS web-build
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY content/ /src/content/
COPY web/ /src/web/
RUN npm run build

FROM golang:1.26-alpine AS go-build
ENV GOTOOLCHAIN=auto
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY content/ ./content/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web-build /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/personal-website ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=go-build /out/personal-website /personal-website
USER nonroot:nonroot
EXPOSE 8080 8081
ENTRYPOINT ["/personal-website"]
