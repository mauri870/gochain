.PHONY: all build test clean

all: clean build

build:
	go build -o bin/ ./cmd/...

test:
	go vet ./...
	go test -count=1 -race ./...

clean:
	rm -f bin/*
