VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# Multi-arch push: make push REGISTRY=hub.example.com/team (needs docker buildx and a registry login).
REGISTRY ?= hub.homelab.local/homelab
IMAGE ?= $(REGISTRY)/tcm
PLATFORMS ?= linux/amd64,linux/arm64

.PHONY: build run test vet image push clean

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

# Docker v2 media types and no attestations: some registries (e.g. Harbor behind RouterOS
# container pulls) do not handle OCI indexes with provenance manifests.
push:
	docker buildx build --platform $(PLATFORMS) --build-arg VERSION=$(VERSION) \
		--provenance=false --sbom=false \
		--output 'type=image,"name=$(IMAGE):$(VERSION),$(IMAGE):latest",push=true,oci-mediatypes=false' .

clean:
	go clean
	$(RM) bin/tcm
