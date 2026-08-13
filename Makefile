BIN := dusk-plugin-karakeep
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build check test vet live clean

build:
	go build -ldflags '$(LDFLAGS)' -o bin/$(BIN) ./cmd/$(BIN)

check: vet test

vet:
	go vet ./...

test:
	go test -race ./...

# Against a real Karakeep, reading only. It reports what the curated subtree
# holds, which is how the shape of a live collection is checked without a
# fixture claiming to be one. Skipped without a target.
live:
	KARAKEEP_URL=$(KARAKEEP_URL) KARAKEEP_API_KEY=$(KARAKEEP_API_KEY) go test -run TestLive -v ./pkg/karakeep

clean:
	rm -rf bin
