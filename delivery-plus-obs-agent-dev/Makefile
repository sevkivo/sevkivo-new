.PHONY: test vet fmt-check build bench fuzz up down certs
fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
vet:
	go vet ./...
test: fmt-check vet
	go test -race -count=1 ./...
# Timing-sensitive packages, repeated to shake out flakiness.
flaky:
	go test -race -count=20 ./internal/source ./internal/batch ./internal/queue ./internal/pipeline
bench:
	go test -run '^$$' -bench PerRecord -benchmem ./internal/pipeline
fuzz:
	go test -run '^$$' -fuzz FuzzRedactString -fuzztime 30s ./internal/redact
	go test -run '^$$' -fuzz FuzzNormalizeApply -fuzztime 30s ./internal/normalize
build:
	CGO_ENABLED=0 go build -trimpath -o bin/obs-agent ./cmd/agent
certs:
	sh deploy/compose/certs/gen-certs.sh
up: certs
	docker compose -f deploy/compose/docker-compose.yml up -d --build
down:
	docker compose -f deploy/compose/docker-compose.yml down
