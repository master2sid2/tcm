VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build run test vet image clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/tcm ./cmd/tcm

run: build
	./bin/tcm -data-dir ./data

test:
	go test ./...

vet:
	go vet ./...

image:
	docker build --build-arg VERSION=$(VERSION) -t tcm:$(VERSION) .

clean:
	go clean
	$(RM) bin/tcm
