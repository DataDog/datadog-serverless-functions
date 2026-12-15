BINARY_NAME := bootstrap
VERSION_FILE := cmd/forwarder/main.go
VERSION := $(shell perl -ne 'print $$1 if /var\s+Version\s*=\s*"([^"]+)"/' $(VERSION_FILE))

GOOS := linux
GOARCH := arm64
GO_BUILD_FLAGS ?= -tags lambda.norpc -ldflags="-s -X main.Version=$(VERSION)" -installsuffix nocgo

.PHONY: build
build:
	GOOS=$(GOOS) GOARCH=$(GOARCH) GOFIPS140=off go build $(GO_BUILD_FLAGS) -o $(BINARY_NAME) ./cmd/forwarder/

.PHONY: build-fips
build-fips: GOFIPS140 := v1.26.0
build-fips: GOTOOLCHAIN := go1.27.5 # v1.27.5 has CMVP Certificate #5581 (see https://go.dev/doc/security/fips140#go-cryptographic-module-v1260)
build-fips:
	GOOS=$(GOOS) GOARCH=$(GOARCH) GOFIPS140=$(GOFIPS140) GOTOOLCHAIN=$(GOTOOLCHAIN) go build $(GO_BUILD_FLAGS) -o $(BINARY_NAME) ./cmd/forwarder/

GO_TEST_FLAGS ?= -shuffle=on -race

.PHONY: test
test:
	go test $(GO_TEST_FLAGS) ./...

ZIP_PREFIX := aws-dd-forwarder
ZIP_NAME := $(ZIP_PREFIX)-$(VERSION).zip
ZIP_NAME_FIPS := $(ZIP_PREFIX)-$(VERSION)-fips.zip
LICENSE_FILES := LICENSE NOTICE LICENSE-3rdparty.csv LICENSES

.PHONY: package
package: build
	rm -f $(ZIP_NAME)
	zip -r $(ZIP_NAME) $(BINARY_NAME) $(LICENSE_FILES)

.PHONY: package-fips
package-fips: build-fips
	rm -f $(ZIP_NAME_FIPS)
	zip -r $(ZIP_NAME_FIPS) $(BINARY_NAME) $(LICENSE_FILES)

.PHONY: clean
clean:
	rm -f $(BINARY_NAME) $(ZIP_PREFIX)-*.zip $(ZIP_PREFIX)-*.sha256

REGION ?=
FUNCTION_NAME ?=

.PHONY: deploy
deploy: package
	@test -n "$(REGION)" || (echo "REGION is required" && exit 1)
	@test -n "$(FUNCTION_NAME)" || (echo "FUNCTION_NAME is required" && exit 1)
	aws lambda update-function-code \
		--region $(REGION) \
		--function-name $(FUNCTION_NAME) \
		--zip-file fileb://$(ZIP_NAME)

.PHONY: lint
lint:
	golangci-lint run ./...

.PHONY: audit
audit:
	go vet ./...
	go tool govulncheck

.PHONY: generate
generate:
	go generate ./...

.PHONY: licenses
licenses:
	./scripts/update_licenses.sh
