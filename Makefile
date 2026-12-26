BINDIR ?= $(HOME)/.local/bin

.PHONY: release install
release:
	go build -trimpath -ldflags="-s -w" -o bin/tfgo ./cmd/tfgo

install: release
	mkdir -p "$(BINDIR)"
	install -m 755 bin/tfgo "$(BINDIR)/tfgo"
