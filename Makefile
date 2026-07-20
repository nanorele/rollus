APP_NAME=rollus.exe

# Development build (console visible for logs).
build:
	go build -o $(APP_NAME) ./cmd

run:
	go run ./cmd

# Release build: no console window, stripped, trimmed paths.
release:
	go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin/$(APP_NAME) ./cmd

test:
	go test ./internal/...

vet:
	go vet ./...

clean:
	@if exist $(APP_NAME) del $(APP_NAME)
	@if exist bin rmdir /s /q bin

.PHONY: build run release test vet clean
