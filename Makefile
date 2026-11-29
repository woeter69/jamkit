.PHONY: test race vet demo proto proto-swift test-swift sql migrate

test:
	cd backend && go test -count=1 ./...

race:
	cd backend && go test -race -count=1 ./...

vet:
	cd backend && go vet ./...

demo:
	cd backend && go run ./cmd/simulator

proto:
	./scripts/generate-proto.sh

proto-swift:
	./scripts/generate-swift-proto.sh

test-swift:
	./scripts/test-swift.sh

sql:
	./scripts/generate-sql.sh

migrate:
	cd backend && go run ./cmd/migrate
