.PHONY: dev-api dev-web build-web build test run clean

PORT ?= 8080
INTERNAL_PORT ?= 8081
INTERNAL_API_TOKEN ?=
NVM_LOAD = export NVM_DIR="$$HOME/.nvm" && [ -s "$$NVM_DIR/nvm.sh" ] && . "$$NVM_DIR/nvm.sh" &&

dev-api:
	PORT=$(PORT) INTERNAL_PORT=$(INTERNAL_PORT) INTERNAL_API_TOKEN="$(INTERNAL_API_TOKEN)" go run ./cmd/server

dev-web:
	$(NVM_LOAD) cd web && npm run dev

build-web:
	$(NVM_LOAD) cd web && npm run build

build: build-web
	mkdir -p bin
	go build -o bin/personal-website ./cmd/server

test:
	go test -v -race ./...

run: build
	PORT=$(PORT) INTERNAL_PORT=$(INTERNAL_PORT) INTERNAL_API_TOKEN="$(INTERNAL_API_TOKEN)" ./bin/personal-website

clean:
	rm -rf bin web/dist/* web/.astro
	touch web/dist/.gitkeep
