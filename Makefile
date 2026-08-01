.PHONY: run fmt fmt-check test vet check build clean docker-up docker-atlas docker-down

run:
	go run ./cmd/app

fmt:
	gofmt -w $$(find . -name '*.go' -type f)

fmt-check:
	@test -z "$$(gofmt -l $$(find . -name '*.go' -type f))"

vet:
	go vet ./...

test:
	go test -race ./...

check: fmt-check test vet build

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/forum-api ./cmd/app

clean:
	rm -rf bin forum-api

docker-up:
	docker compose up --build

docker-atlas:
	docker compose -f docker-compose.atlas.yml --env-file .env.local up --build

docker-down:
	docker compose down
