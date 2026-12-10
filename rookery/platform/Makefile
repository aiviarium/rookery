# What scripts/check does not (see the repository's AGENTS.md): regenerating
# the interface files and a Postgres for the tests. Run from this folder.

GO        ?= go

# The Postgres the tests clone their databases from.
PG_NAME  ?= rookery-test-pg
PG_PORT  ?= 55434
PG_IMAGE ?= postgres:17-alpine
PG_URL   ?= postgres://rookery:rookery-test@127.0.0.1:$(PG_PORT)/postgres?sslmode=disable

.PHONY: help gen pg-up pg-down

help:
	@echo "gen            write the files generated from ../interfaces/: documents, vectors and docs"
	@echo "pg-up, pg-down a local Postgres for the tests ($(PG_NAME) on 127.0.0.1:$(PG_PORT)); then ROOKERY_TEST_POSTGRES=... go test ./..."

gen:
	../interfaces/heron/generate.sh
	cd ../interfaces && $(GO) run ./cmd/gen

pg-up:
	@if ! docker inspect $(PG_NAME) >/dev/null 2>&1; then \
	  docker run -d --name $(PG_NAME) -e POSTGRES_USER=rookery -e POSTGRES_PASSWORD=rookery-test \
	    -p 127.0.0.1:$(PG_PORT):5432 $(PG_IMAGE) -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null; \
	else docker start $(PG_NAME) >/dev/null; fi
	@for i in $$(seq 1 60); do docker exec $(PG_NAME) pg_isready -h 127.0.0.1 -U rookery -q && break; sleep 0.5; done; \
	docker exec $(PG_NAME) pg_isready -h 127.0.0.1 -U rookery -q || { echo "Postgres did not start within 30 s; see docker logs $(PG_NAME)"; exit 1; }
	@echo "export ROOKERY_TEST_POSTGRES='$(PG_URL)'"

pg-down:
	docker rm -f $(PG_NAME) >/dev/null 2>&1 || true
