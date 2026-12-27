BIN := bin/magpie

# Platforms release binaries are built for.
PLATFORMS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/amd64 windows/arm64

.PHONY: build wasm test vet lint vuln cross fmt-check check

## build: compile the CLI into bin/magpie
build:
	go build -trimpath -o $(BIN) ./cmd/magpie

## wasm: build the picture converter for a web browser into dist/ (pixoo.wasm and Go's wasm_exec.js)
wasm:
	GOOS=js GOARCH=wasm go build -trimpath -o dist/pixoo.wasm ./cmd/pixoo-wasm
	cp -f "$$(go env GOROOT)/lib/wasm/wasm_exec.js" dist/wasm_exec.js

## test: run all tests with the race detector (extra flags: make test TESTFLAGS=...)
TESTFLAGS ?=
test:
	go test -race $(TESTFLAGS) ./...

## vet: run the Go toolchain's own static checks
vet:
	go vet ./...

## lint: run staticcheck (version pinned in go.mod as a tool)
lint:
	go tool staticcheck ./...

## vuln: report known vulnerabilities in code the program can reach (needs network)
vuln:
	go tool govulncheck ./...

## cross: check that every release platform compiles
cross:
	@for p in $(PLATFORMS); do \
		echo "build $$p"; \
		GOOS=$${p%/*} GOARCH=$${p#*/} go build -o /dev/null ./... || exit 1; \
	done

## fmt-check: fail if any file is not gofmt-formatted
fmt-check:
	@out="$$(gofmt -l .)"; \
	if [ -n "$$out" ]; then echo "These files need gofmt:"; echo "$$out"; exit 1; fi

## check: the code checks CI runs, one step after another (also under make -j).
## Needs network for govulncheck.
check:
	$(MAKE) fmt-check
	$(MAKE) vet
	$(MAKE) lint
	$(MAKE) vuln
	$(MAKE) cross
	$(MAKE) test
