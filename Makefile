# What scripts/check does not: the real-machine suites (nightly, and by hand),
# the release files and a hub with fakes for developing clients.

GO        ?= go
# The bound is for hangs, not speed.
TEST_TIMEOUT ?= 3m
E2E_TIMEOUT  ?= 5m
# The apply contract installs a desktop for real.
CONTRACT_TIMEOUT ?= 15m
# The machine images: the Docker and Incus container
# images $(MACHINE_IMAGE), their apply variant $(MACHINE_IMAGE)-apply (the
# e2e's hosts) and the Incus VM image $(MACHINE_IMAGE)-vm. Incus from a shell older than the incus-admin group:
# INCUS="sg incus-admin -c".
MACHINE_IMAGE ?= rookery-machine

.PHONY: help e2e e2e-machines e2e-docker e2e-nest apply-contract machine-images engine-contract dev-hub cross dist

help:
	@echo "e2e            rookery server install root@ADDRESS over SSH into an Incus container, then hosts, applies and machines"
	@echo "e2e-machines   a node in an Incus container makes machines, from a server in the test's process"
	@echo "e2e-docker     Docker mode's whole install on this machine's Docker: images, install, the local host, backup and restore"
	@echo "e2e-nest       rookery server install --nest over SSH: the server is a nest of its own and makes a machine"
	@echo "apply-contract the fake Ansible against ansible-playbook, in an Incus container"
	@echo "machine-images the machine images for Docker and Incus and their apply variant, rebuilt when the recipe changes or weekly"
	@echo "engine-contract the Incus and Docker fakes against the real engines here"
	@echo "dev-hub        a Rookery with fakes on loopback for developing clients (FRONTEND=dir serves a web build)"
	@echo "cross          build the CLI for macOS and Windows, as a check"
	@echo "dist           the release's files in $(DIST): rookery and magpie for each system, webdev, the install scripts, the JS packages, the manifests, cli.json and SHA256SUMS"
	@echo "The checks are scripts/check."

# rookery/e2e is its own module, outside go.work (GOWORK from the environment
# may name a workspace that has it, as scripts/go-work writes). It needs Incus (a
# member of incus-admin) and Docker. e2e is the
# whole of it, from the install over SSH; e2e-machines only the machines,
# from a server in the test's process.
E2E = cd rookery/e2e && ROOKERY_MACHINE_IMAGE=$(MACHINE_IMAGE) GOWORK=$${GOWORK:-off} $(GO) test -tags e2e -count=1 -v

e2e: machine-images
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestInstallOverSSH ./

e2e-machines: machine-images
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestMachines ./

# Docker mode's whole install on this machine's Docker. It is not in CI:
# a later testing pass runs it.
e2e-docker:
	scripts/e2e-docker.sh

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

# A Rookery with fakes and a fake host, on loopback, for developing clients
# against: it prints its address, tokens and the configuration a desktop page
# gets. Rookery has no UI; FRONTEND serves a client's web build at its root.
dev-hub:
	$(GO) run ./rookery/cmd/webdev $(if $(FRONTEND),-frontend $(FRONTEND))

# The release (.github/workflows/release.yml): one static binary for each
# system, which embeds the Ansible role and the built-in plugins, named as install.sh and
# install.ps1 fetch them; webdev-linux-amd64, the hub with fakes that
# clients' CI runs against; the install scripts; release.json, the
# release manifest the program for this machine prints; and SHA256SUMS
# over all of them, with the platform program's files under magpie- names
# (rookery/platform/Makefile).
# VERSION is a tag without its v.
DIST    ?= dist
VERSION ?= $(shell git describe --tags --match 'v*' 2>/dev/null | sed 's/^v//')
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
RELEASE_TARGETS = linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
# SPARROW_TAG: the release of the Sparrow this Rookery installs as its hub.
SPARROW_TAG ?=
LDFLAGS = -s -w -X main.version=$(or $(VERSION),0.0.0-dev+$(shell git rev-parse --short HEAD)) -X main.commit=$(COMMIT) $(if $(SPARROW_TAG),-X github.com/aiviarium/rookery/rookery/install.sparrowTag=$(SPARROW_TAG))
HOST_TARGET = $(shell $(GO) env GOHOSTOS)-$(shell $(GO) env GOHOSTARCH)$(if $(filter windows,$(shell $(GO) env GOHOSTOS)),.exe)

dist:
	@mkdir -p $(DIST)
	@for t in $(RELEASE_TARGETS); do os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
	  echo "rookery-$$os-$$arch$$ext"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/rookery-$$os-$$arch$$ext ./rookery/cmd/rookery || exit 1; done
	@echo webdev-linux-amd64
	@CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "-s -w" -o $(DIST)/webdev-linux-amd64 ./rookery/cmd/webdev
	cp install.sh install.ps1 $(DIST)/
	tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -cf - recipes | gzip -n > $(DIST)/recipes.tar.gz
	scripts/pack-js.sh $(DIST) $(VERSION)
	$(DIST)/rookery-$(HOST_TARGET) version --json > $(DIST)/release.json
	$(DIST)/rookery-$(HOST_TARGET) help --json > $(DIST)/cli.json
	$(MAKE) -C rookery/platform dist-files DIST=$(abspath $(DIST)) VERSION=$(VERSION) COMMIT=$(COMMIT)
	cd $(DIST) && sha256sum rookery-* webdev-* magpie-* install.sh install.ps1 recipes.tar.gz release.json cli.json > SHA256SUMS

cross:
	@for t in darwin/amd64 darwin/arm64 windows/amd64; do \
	  CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} $(GO) build -o /dev/null ./rookery/cmd/rookery || exit 1; done
