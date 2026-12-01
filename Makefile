# Rookery: rookery/ (the domain, the CLI, cmd/), platform/ and interfaces/
# in one Go workspace (go.work), with sdk/, host/ and web/ in TypeScript.
# Every job of .github/workflows/ci.yml is one target here, and runs the
# same way on a laptop.

GO        ?= go
GOFLAGS   ?=
LINT      ?= golangci-lint
LINT_VERSION ?= v2.14.0
# Unit tests are bounded: nothing may stall.
TEST_TIMEOUT ?= 60s
E2E_TIMEOUT  ?= 5m
# The apply contract installs a desktop for real.
CONTRACT_TIMEOUT ?= 15m
# The machine images: the Docker and Incus container
# images $(MACHINE_IMAGE), their apply variant $(MACHINE_IMAGE)-apply (the
# e2e's hosts) and the Incus VM image $(MACHINE_IMAGE)-vm. Incus from a shell older than the incus-admin group:
# INCUS="sg incus-admin -c".
MACHINE_IMAGE ?= rookery-machine

# The Postgres the platform's tests clone their databases from.
PG_NAME  ?= rookery-go-pg
PG_PORT  ?= 55433
PG_IMAGE ?= postgres:17-alpine
PG_URL   ?= postgres://rookery:rookery-test@127.0.0.1:$(PG_PORT)/postgres?sslmode=disable

DOMAIN    = ./rookery/... ./interfaces/...
PLATFORM  = ./platform/...

.PHONY: help go-check build vet lint fmt-check test gen-check platform-test integration e2e e2e-machines pg-up pg-down go-test e2e-nest \
	bun-check bun-deps host-bundle host-bundle-check exthost-test plugin-definitions apply-contract machine-images engine-contract web-check web-tokens sparrow-update web-bundle web-bundle-check web-e2e web-editor-e2e web-editor-console-e2e web-code-e2e web-dev \
	media-iso boot-test cross dist sh-check vale cli-reference cli-reference-check

help:
	@echo "go-check       build, vet, lint, gofmt and the unit tests (CI's first job)"
	@echo "test           the unit tests of rookery/ and interfaces/ (no Postgres)"
	@echo "platform-test  the platform's tests on Postgres (make pg-up first)"
	@echo "integration    the whole binary with the platform on Postgres"
	@echo "go-test        go test ./... over the workspace, the 30 s budget"
	@echo "e2e            rookery server install root@ADDRESS over SSH into an Incus container, then hosts, applies and machines"
	@echo "e2e-machines   a node in an Incus container makes machines, from a server in the test's process"
	@echo "e2e-nest       rookery server install --nest over SSH: the server is a nest of its own and makes a machine"
	@echo "pg-up, pg-down a local Postgres for the tests ($(PG_NAME) on 127.0.0.1:$(PG_PORT))"
	@echo "bun-check      biome, tsc and bun test for sdk/ and host/"
	@echo "host-bundle    build the extension host into platform/exthost/bundle"
	@echo "bun-deps       bun install, for the tests that run plugins from the checkout"
	@echo "exthost-test   the extension host and the plugins on the real Bun host, from Go"
	@echo "plugin-definitions evaluate the built-in plugins' plugin.ts into rookery/plugins/definitions"
	@echo "apply-contract the fake Ansible against ansible-playbook, in an Incus container"
	@echo "machine-images the machine images for Docker and Incus and their apply variant, rebuilt when the recipe changes or weekly"
	@echo "engine-contract the Incus and Docker fakes against the real engines here"
	@echo "web-check      biome, tsc, bun test and the token lint for web/, the console's module"
	@echo "web-tokens     Sparrow's token lint over web/src: colours, radii and font sizes are --sp-* tokens"
	@echo "sparrow-update Packs Sparrow's JS packages from ../sparrow (or SPARROW_DIR) into vendor/sparrow"
	@echo "web-bundle     build the console's module into rookery/console/bundle"
	@echo "web-e2e        the console in Sparrow's desktop page, in headless Chromium, against an in-process hub"
	@echo "web-editor-e2e the rich-text editor in headless Chromium and WebKit, at desktop and phone size"
	@echo "web-editor-console-e2e  the editor in the console in Sparrow's shell, on Postgres (make pg-up first)"
	@echo "web-code-e2e   the code editor (Monaco) in headless Chromium: highlighting, theme and keys"
	@echo "web-dev        a hub with fakes and a fake host serving the desktop page, to try the console in a browser"
	@echo "media-iso      download Ubuntu Server's ISO for the boot test, checked against SHA256SUMS"
	@echo "boot-test      the installer media in QEMU: USB and ISO install unattended and enrol (needs KVM)"
	@echo "cross          build the CLI for macOS and Windows, as a check"
	@echo "dist           the release's files in $(DIST): rookery for each system and SHA256SUMS"
	@echo "sh-check       the shell syntax of install.sh and the recipes"
	@echo "vale           Vale on the docs and the plugins' guides"
	@echo "cli-reference  write the docs' command reference from rookery help --markdown"
	@echo "cli-reference-check  the command reference matches the program"

go-check: build vet fmt-check lint test gen-check

build:
	$(GO) build $(DOMAIN) $(PLATFORM)

vet:
	$(GO) vet $(DOMAIN) $(PLATFORM)
	$(GO) vet -tags boot ./rookery/media/boottest/

fmt-check:
	@out=$$(gofmt -l rookery platform interfaces); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint:
	@if command -v $(LINT) >/dev/null 2>&1; then L=$(LINT); else L="$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(LINT_VERSION)"; fi; \
	$$L run ./rookery/... ./platform/... ./interfaces/...

# The tests of embedded Nebula skip themselves under -race (a data race in
# Nebula 1.12.0, see rookery/internal/race), so they run again without it.
NEBULA_TESTS = ./rookery/mesh/... ./rookery/meshclient/... ./rookery/meshfacet/... ./rookery/hostd/...

test:
	$(GO) test -race -timeout $(TEST_TIMEOUT) $(DOMAIN) ./platform/seal/... ./platform/api/... ./platform/facets/... ./platform/internal/... ./platform/jobs/... ./platform/events/... ./platform/filter/...
	$(GO) test -timeout $(TEST_TIMEOUT) $(NEBULA_TESTS)

gen-check:
	cd interfaces && $(GO) run ./cmd/gen -check

# The built-in plugins' definitions, evaluated by the sandbox, so a
# machine without Bun has them; exthost-test says when they are stale.
plugin-definitions: host-bundle
	ROOKERY_UPDATE_DEFINITIONS=1 $(GO) test -count=1 -run TestBuiltinDefinitionsAreCurrent ./rookery/cmd/rookery/

platform-test:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -race -timeout $(TEST_TIMEOUT) $(PLATFORM)

integration:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -race -timeout $(TEST_TIMEOUT) -run Integration -count=1 ./rookery/cmd/...

go-test:
	ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} $(GO) test -timeout $(TEST_TIMEOUT) $(DOMAIN) $(PLATFORM)

# rookery/e2e is its own module (chromedp), outside the workspace. It needs
# Incus (a member of incus-admin) and Docker; e2e also Chrome. e2e is the
# whole of it, from the install over SSH; e2e-machines only the machines,
# from a server in the test's process (pull requests run it).
E2E = cd rookery/e2e && ROOKERY_MACHINE_IMAGE=$(MACHINE_IMAGE) GOWORK=off $(GO) test -tags e2e -count=1 -v

e2e: machine-images
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestInstallOverSSH ./

e2e-machines: machine-images
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestMachines ./

# The server as a nest of its own, which makes a real machine.
NEST_TIMEOUT ?= 15m
e2e-nest: machine-images
	$(E2E) -timeout $(NEST_TIMEOUT) -run TestServerNest ./

apply-contract: machine-images
	$(E2E) -timeout $(CONTRACT_TIMEOUT) -run TestApplyContract ./

# One recipe, rookery/machine/image, in two variants; the script does
# nothing while the images are current. The VM image is Ubuntu's cloud image, copied once.
machine-images:
	NAME=$(MACHINE_IMAGE) rookery/machine/image/build.sh
	@if [ -n "$$INCUS" ]; then I="$$INCUS"; else I="sh -c"; fi; \
	if $$I "incus list" >/dev/null 2>&1 && ! $$I "incus image show $(MACHINE_IMAGE)-vm" >/dev/null 2>&1; then \
	  NAME=$(MACHINE_IMAGE)-vm rookery/machine/image/vm.sh; fi

# The fakes' contract against this machine's Incus and Docker, with the
# machine image (make machine-images).
engine-contract: machine-images
	ROOKERY_ENGINE_CONTRACT=1 ROOKERY_MACHINE_IMAGE=$(MACHINE_IMAGE) $(GO) test -timeout $(TEST_TIMEOUT) -count=1 -run 'TestReal' ./rookery/machine/enginetest/

pg-up:
	@if ! docker inspect $(PG_NAME) >/dev/null 2>&1; then \
	  docker run -d --name $(PG_NAME) -e POSTGRES_USER=rookery -e POSTGRES_PASSWORD=rookery-test \
	    -p 127.0.0.1:$(PG_PORT):5432 $(PG_IMAGE) -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null; \
	else docker start $(PG_NAME) >/dev/null; fi
	@for i in $$(seq 1 60); do docker exec $(PG_NAME) pg_isready -U rookery -q && break; sleep 0.5; done; \
	docker exec $(PG_NAME) pg_isready -U rookery -q || { echo "Postgres did not start within 30 s; see docker logs $(PG_NAME)"; exit 1; }
	@echo "export ROOKERY_TEST_POSTGRES='$(PG_URL)'"

pg-down:
	docker rm -f $(PG_NAME) >/dev/null 2>&1 || true

# The plugin SDK and the extension host (TypeScript, on Bun). Sparrow's
# packages come from vendor/sparrow (make sparrow-update).
BUN ?= bun

# The TypeScript packages the host, the SDK and the fixture plugins
# import, from bun.lock. Tests that run plugins skip without them.
bun-deps:
	@test -e node_modules/@rookery/sdk/package.json || $(BUN) install --frozen-lockfile

bun-check: bun-deps
	$(BUN)x biome ci sdk host rookery/plugins platform/plugins/testdata
	$(BUN)x tsc -p sdk/tsconfig.json --noEmit
	$(BUN)x tsc -p host/tsconfig.json --noEmit
	$(BUN)x tsc -p rookery/plugins/tsconfig.json --noEmit
	$(BUN) test sdk/test host/test

# rookery embeds the host's bundle; CI checks it matches the sources.
host-bundle: bun-deps
	cd host && $(BUN) run build

host-bundle-check: host-bundle
	@out=$$(git status --porcelain -- platform/exthost/bundle); if [ -n "$$out" ]; then \
	  echo "platform/exthost/bundle is out of date; run make host-bundle:"; echo "$$out"; exit 1; fi

exthost-test: bun-deps
	$(GO) test -race -timeout $(TEST_TIMEOUT) ./platform/exthost/... ./platform/plugins/...
	$(GO) test -race -timeout $(TEST_TIMEOUT) -run 'TestFixturePluginThroughTheHub|TestBuiltinDefinitionsAreCurrent' ./rookery/cmd/rookery/

# The console's web module (web/, Solid on Sparrow's UI kit). The kit comes
# from vendor/sparrow, like the SDK's and the host's Sparrow.
web-check:
	cd web && $(BUN) install --frozen-lockfile
	cd web && $(BUN) run lint
	cd web && $(BUN) run typecheck
	cd web && $(BUN) run test
	$(MAKE) web-tokens

# Colours, radii and font sizes in web/src are Sparrow's --sp-* tokens, as
# Sparrow's token lint (in the kit's package) checks them.
web-tokens:
	cd web && $(BUN) run lint:tokens

# Packs Sparrow's JavaScript packages from a checkout ($$SPARROW_DIR, else
# ../sparrow) into vendor/sparrow and reinstalls. Commit vendor/sparrow and
# both lockfiles afterwards.
sparrow-update:
	$(BUN) tools/sparrow-update.ts

# rookery embeds the module's bundle; CI checks it matches the sources.
web-bundle:
	cd web && $(BUN) run build

web-bundle-check: web-bundle
	@out=$$(git status --porcelain -- rookery/console/bundle); if [ -n "$$out" ]; then \
	  echo "rookery/console/bundle is out of date; run make web-bundle:"; echo "$$out"; exit 1; fi

# The console in Sparrow's web client (embedded in its webclient package), in
# headless Chromium driven by playwright-core, against rookery/cmd/webdev.
# PLAYWRIGHT_CHROMIUM names the browser; else playwright's own download.
web-e2e: web-bundle
	cd web && timeout 300 $(BUN) run e2e

# The rich-text editor on a page of its own, in headless Chromium and WebKit, each at desktop size and as a phone:
# typing, caret, selection, composition, paste and undo. WEBKIT_LIBS adds libraries Playwright's WebKit needs on a
# distribution it doesn't build for.
web-editor-e2e:
	cd web && timeout 300 $(BUN) run e2e:editor

# The editor where people use it: a project's About in the console, in Sparrow's shell, against webdev on Postgres
# (ROOKERY_TEST_POSTGRES), with real keys in Chromium and WebKit at desktop and phone size, and its kit menu.
web-editor-console-e2e: web-bundle
	cd web && ROOKERY_TEST_POSTGRES=$${ROOKERY_TEST_POSTGRES:-$(PG_URL)} timeout 400 $(BUN) run e2e:editor-console

# The code editor's module as it ships (rookery/console/bundle/code.js) on a page of its own, in headless Chromium.
web-code-e2e: web-bundle
	cd web && timeout 300 $(BUN) run e2e:code

# The same server for a person: it prints the page's address.
web-dev: web-bundle
	$(GO) run ./rookery/cmd/webdev

# The installer media. The boot test builds the USB image and the
# ISO from Ubuntu's ISO, boots each in QEMU on a blank disk, and waits until
# the installed machine shows online in `rookery host list` of a server in
# the test's process. It needs KVM, qemu-system-x86_64, qemu-img, xorriso
# and OVMF; ROOKERY_BOOT_ISO uses an ISO already here. It is not part of
# pull requests (.github/workflows/media.yml runs it weekly).
BOOT_CACHE   ?= $(HOME)/.cache/rookery-boot
BOOT_TIMEOUT ?= 30m

media-iso:
	$(GO) run ./rookery/cmd/rookery media fetch --dir $(BOOT_CACHE)

boot-test:
	ROOKERY_BOOT_CACHE=$${ROOKERY_BOOT_CACHE:-$(BOOT_CACHE)} $(GO) test -tags boot -timeout $(BOOT_TIMEOUT) -count=1 -v -run TestBoot ./rookery/media/boottest/

# The release (.github/workflows/release.yml): one static binary for each
# system, which embeds the extension host's bundle, the console's module,
# the Ansible role and the built-in plugins, named as install.sh and
# install.ps1 fetch them, and SHA256SUMS. VERSION is a tag without its v.
DIST    ?= dist
VERSION ?= $(shell git describe --tags --match 'v*' 2>/dev/null | sed 's/^v//')
RELEASE_TARGETS = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
LDFLAGS = -s -w -X main.version=$(or $(VERSION),0.0.0-dev+$(shell git rev-parse --short HEAD))

dist:
	@mkdir -p $(DIST)
	@for t in $(RELEASE_TARGETS); do os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
	  echo "rookery-$$os-$$arch$$ext"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/rookery-$$os-$$arch$$ext ./rookery/cmd/rookery || exit 1; done
	cd $(DIST) && sha256sum rookery-* > SHA256SUMS

cross:
	@for t in darwin/amd64 darwin/arm64 windows/amd64; do \
	  CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} $(GO) build -o /dev/null ./rookery/cmd/rookery || exit 1; done

sh-check:
	sh -n install.sh
	bash -n recipes/rescue-install/install.sh
	@if command -v shellcheck >/dev/null; then shellcheck install.sh recipes/rescue-install/install.sh; fi

vale:
	vale --output=line --minAlertLevel=warning docs/AGENTS.md docs/content/docs rookery/plugins/*/guide.md

# The docs' command reference is the program's own: rookery help --markdown.
CLI_REFERENCE = docs/content/docs/(guide)/reference/cli.mdx

cli-reference:
	$(GO) run ./rookery/cmd/rookery help --markdown > '$(CLI_REFERENCE)'

cli-reference-check:
	@$(GO) run ./rookery/cmd/rookery help --markdown | diff -u '$(CLI_REFERENCE)' - || { \
	  echo "$(CLI_REFERENCE) is out of date; run make cli-reference"; exit 1; }
