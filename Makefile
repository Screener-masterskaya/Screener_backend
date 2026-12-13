APP_NAME := screener
BIN_PATH := bin/$(APP_NAME)

.PHONY: run build test lint up down

run:
	go run ./cmd/$(APP_NAME)

build:
	mkdir -p bin
	go build -o $(BIN_PATH) ./cmd/$(APP_NAME)

test:
	go test -race ./...

lint:
	go vet ./...

.PHONY: lint-api
lint-api:
	go run github.com/daveshanley/vacuum@v0.43.0 lint --no-update-check --ruleset api/vacuum.yaml api/openapi.yaml

# gen перегенерирует внутренний код по OpenAPI-спеке. Сгенерированный файл коммитится.
.PHONY: gen

gen:
	go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml

# Tailwind standalone CLI: один бинарник без npm. Скачивается в bin/ и проверяется по sha256 из релиза.
TAILWIND_VERSION := v4.3.5
TAILWIND_OS := $(shell uname -s | sed -e 's/Darwin/macos/' -e 's/Linux/linux/')
TAILWIND_ARCH := $(shell uname -m | sed -e 's/x86_64/x64/' -e 's/aarch64/arm64/')
TAILWIND_ASSET := tailwindcss-$(TAILWIND_OS)-$(TAILWIND_ARCH)
TAILWIND_URL := https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)
TAILWIND := bin/$(TAILWIND_ASSET)-$(TAILWIND_VERSION)

.PHONY: css

# css пересобирает internal/web/static/app.css. Запускать после правки шаблонов или tailwind.css
# и коммитить результат: Docker и go run собирают приложение без Tailwind.
css: $(TAILWIND)
	$(TAILWIND) -i internal/web/tailwind.css -o internal/web/static/app.css --minify

$(TAILWIND):
	mkdir -p bin
	curl -fsSL -o $@.tmp $(TAILWIND_URL)/$(TAILWIND_ASSET)
	@expected=$$(curl -fsSL $(TAILWIND_URL)/sha256sums.txt | awk '$$2 == "./$(TAILWIND_ASSET)" {print $$1}'); \
	actual=$$(shasum -a 256 $@.tmp | awk '{print $$1}'); \
	if [ -z "$$expected" ] || [ "$$expected" != "$$actual" ]; then \
		echo "tailwindcss: checksum mismatch for $(TAILWIND_ASSET)" >&2; rm -f $@.tmp; exit 1; \
	fi
	chmod +x $@.tmp
	mv $@.tmp $@

up:
	docker compose up -d --build --wait

down:
	docker compose down
.PHONY: migrate-up migrate-down migrate-status migrate-create test-migrations

export name

migrate-up migrate-down migrate-status:
	docker compose run --rm -T --build migrate $(@:migrate-%=%)

migrate-create:
	@test -n "$$name" || { echo 'Usage: make migrate-create name=migration_name' >&2; exit 1; }
	docker compose run --rm -T --build --no-deps --user "$$(id -u):$$(id -g)" migrate create "$$name" sql

test-migrations:
	sh scripts/test-migrations.sh

.PHONY: seed seed-check seed-demo

seed-check:
	go run ./cmd/seed --check

seed:
	docker compose run --rm -T --build seed

# seed-demo дополнительно загружает демо-пользователей и отчёт demo-dev.
# Повторный запуск идемпотентен: ID и оценки не меняются.
seed-demo:
	docker compose run --rm -T --build seed ./seed --demo
