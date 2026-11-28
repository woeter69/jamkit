.PHONY: test race vet demo proto sql

test:
	cd backend && go test ./...

race:
	cd backend && go test -race ./...

vet:
	cd backend && go vet ./...

demo:
	cd backend && go run ./cmd/simulator

proto:
	./scripts/generate-proto.sh

sql:
	./scripts/generate-sql.sh
