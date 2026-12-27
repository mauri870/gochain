.PHONY: all build test simulate clean

all: clean build

build:
	go build -o bin/ ./cmd/...

test:
	go vet ./...
	go test -count=1 -race ./...

simulate: build
	go tool goreman start

clean:
	rm -f bin/*
