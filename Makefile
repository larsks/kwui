PKG = $(shell grep '^module ' go.mod | cut -f2 -d ' ')

VERSION = $(shell git describe --tags --exact-match 2> /dev/null || echo dev)

GOFILES = $(shell go list -f '{{range .GoFiles}}{{$$.Dir}}/{{.}}{{"\n"}}{{end}}' ./...)

GOOS   ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
GOARM  ?= $(shell go env GOARM)

buildSuffix ?= -$(GOOS)-$(GOARCH)

KWUI = kwui$(buildSuffix)

BINS = $(KWUI)

COMPILE =	go build -o $@ -ldflags '-X $(PKG)/internal/version.Version=$(VERSION)'

all: $(BINS)

lint:
	golangci-lint run

.PHONY: kwui
kwui: $(KWUI)

$(KWUI): $(GOFILES)
	$(COMPILE) ./cmd/kwui

clean:
	rm -f $(BINS)

realclean:
	rm -f kwui-* kwui
