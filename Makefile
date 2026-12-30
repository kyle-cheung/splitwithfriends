.PHONY: dev-api dev-web build test test-container

dev-api:
	go run ./cmd/server

dev-web:
	cd web && npm run dev

build:
	cd web && npm run build
	CGO_ENABLED=0 go build -o bin/server ./cmd/server

test:
	go test -v ./...

test-container:
	scripts/test-container.sh
