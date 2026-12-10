# What scripts/check does not: the real-machine suites (nightly, and by hand)
# and the release files.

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

.PHONY: help e2e e2e-machines e2e-docker e2e-nest e2e-relay e2e-single e2e-vm apply-contract machine-images engine-contract cross dist

help:
	@echo "e2e            rookery server install root@ADDRESS over SSH into an Incus container, then hosts, applies and machines; a relay; a single machine"
	@echo "e2e-machines   a node in an Incus container makes machines, from a server in the test's process"
	@echo "e2e-docker     Docker mode's whole install on this machine's Docker: images, install, the local host, backup and restore"
	@echo "e2e-nest       rookery server install --nest over SSH: the server is a nest of its own and makes a machine"
	@echo "e2e-relay      a server with no route in behind a relay: install both over SSH, sign in and link a host through it"
	@echo "e2e-single     a single-machine install in a container, which joins as its own host"
	@echo "e2e-vm         e2e, e2e-relay and e2e-single inside an Incus VM with Incus and Docker of its own"
	@echo "apply-contract the fake Ansible against ansible-playbook, in an Incus container"
	@echo "machine-images the machine images for Docker and Incus and their apply variant, rebuilt when the recipe changes or weekly"
	@echo "engine-contract the Incus and Docker fakes against the real engines here"
	@echo "cross          build the CLI for macOS and Windows, as a check"
	@echo "dist           the release's files in $(DIST): rookery for each system, the install scripts, the manifest, cli.json and SHA256SUMS"
	@echo "The checks are scripts/check."

# rookery/e2e is its own module, outside go.work; the workspace scripts/go-work
# writes has it and the Sparrow checkout, unless GOWORK names another. It needs
# Incus (a member of incus-admin) and Docker. e2e is the
# whole of it, from the install over SSH; e2e-machines only the machines,
# from a server in the test's process.
E2E = export GOWORK=$${GOWORK:-$$(scripts/go-work)} && cd rookery/e2e && ROOKERY_MACHINE_IMAGE=$(MACHINE_IMAGE) $(GO) test -tags e2e -count=1 -v

e2e: machine-images
	$(E2E) -timeout $(E2E_TIMEOUT) -run 'TestInstallOverSSH|TestServerRelay|TestSingleMachine' ./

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

e2e-relay:
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestServerRelay ./

e2e-single:
	$(E2E) -timeout $(E2E_TIMEOUT) -run TestSingleMachine ./

# The whole system in one Incus VM, nothing of it on this machine.
VM_TIMEOUT ?= 75m
e2e-vm: machine-images
	$(E2E) -timeout $(VM_TIMEOUT) -run TestInVM ./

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

# The release (.github/workflows/release.yml): one static binary for each
# system, which embeds the Ansible role and the built-in plugins, named as install.sh and
# install.ps1 fetch them; the install scripts; release.json, the
# release manifest the program for this machine prints; and SHA256SUMS
# over all of them.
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
	cp install.sh install.ps1 $(DIST)/
	tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -cf - recipes | gzip -n > $(DIST)/recipes.tar.gz
	$(DIST)/rookery-$(HOST_TARGET) version --json > $(DIST)/release.json
	$(DIST)/rookery-$(HOST_TARGET) help --json > $(DIST)/cli.json
	cd $(DIST) && sha256sum rookery-* install.sh install.ps1 recipes.tar.gz release.json cli.json > SHA256SUMS

cross:
	@for t in darwin/amd64 darwin/arm64 windows/amd64; do \
	  CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} $(GO) build -o /dev/null ./rookery/cmd/rookery || exit 1; done
