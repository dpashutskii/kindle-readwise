VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
DIST := dist/kindle-readwise

.PHONY: test kindle

test:
	go vet ./...
	GOOS=linux GOARCH=arm go vet ./...
	go test ./...

# dist/kindle-readwise is laid out like the Kindle's storage: copy what's inside it to the Kindle.
kindle:
	rm -rf dist
	mkdir -p $(DIST)/extensions/kindle-readwise $(DIST)/documents
	GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" \
		-o $(DIST)/extensions/kindle-readwise/kindle-readwise ./cmd/kindle-readwise
	if [ -d device/extensions ]; then cp -R device/extensions/. $(DIST)/extensions/; fi
	cp device/documents/*.sh $(DIST)/documents/
	cd dist && zip -qrX kindle-readwise-$(VERSION).zip kindle-readwise
