.PHONY: run build test vet fmt tidy clean

run:
	go run ./cmd/compte

build:
	CGO_ENABLED=0 go build -o bin/compte ./cmd/compte

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

tidy:
	go mod tidy

clean:
	rm -rf bin compte.db compte.db-shm compte.db-wal
