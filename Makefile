.PHONY: build test ui fmt vet docker backup smoke

CONTROL_DIR ?= ./data
IMAGE ?= aran:local

## build: compile the aran and aranctl binaries into ./bin
build:
	mkdir -p bin
	go build -o bin/aran ./cmd/aran
	go build -o bin/aranctl ./cmd/aranctl

## test: run the Go test suite
test:
	go test ./...

## ui: install UI dependencies and build the SPA into ui/dist
ui:
	cd ui && npm ci && npm run build

## fmt: format all Go sources
fmt:
	go fmt ./...

## vet: run go vet
vet:
	go vet ./...

## docker: build the container image
docker:
	docker build -t $(IMAGE) .

## backup: back up CONTROL_DIR (default ./data) into ./backups
backup:
	./scripts/backup.sh --out ./backups "$(CONTROL_DIR)"

## smoke: build and run the end-to-end smoke test
smoke:
	./scripts/smoke.sh
