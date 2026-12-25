BINARY := migrator
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo devel)
LDFLAGS := -X github.com/openstor/migrator/cmd.Version=$(VERSION)

.PHONY: all build test vet fmt check clean

all: build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) .

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l .

check: vet test
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed"; gofmt -l .; exit 1)
	git diff --check

clean:
	rm -f $(BINARY) $(BINARY).exe
