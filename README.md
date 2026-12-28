# Screener_backend

## Требования

- Docker с поддержкой Linux-контейнеров
- Docker Compose v2
- Make

Go для запуска через Docker устанавливать не требуется.

## Запуск

Скопируйте пример настроек:

```bash
cp .env.example .env
```

Запустите окружение:

```bash
make up
```
Команда `make up` собирает образы, запускает PostgreSQL и ждёт её готовности.
Затем `migrate` создаёт или обновляет таблицы, а `seed` загружает начальные
справочники. Compose запускает `app` после успешного завершения `seed`.

При ошибке миграции `make up` завершается с ошибкой. Посмотреть причину можно
командой `docker compose logs migrate`.

Проверить состояние контейнеров:

```bash
docker compose ps
```

Приложение доступно по адресу [http://localhost:8080/api/v1/](http://localhost:8080/api/v1/).
Ожидаемый ответ:

```json
{"status":"ok"}
```

## Веб-интерфейс

UI рендерится на сервере: `html/template` + [HTMX](https://htmx.org) + [Tailwind CSS](https://tailwindcss.com),
без JS-сборки и npm. Код - в `internal/web`, шаблоны и статика встроены в бинарник через `embed`.

- [http://localhost:8080/](http://localhost:8080/) - главная;
- [http://localhost:8080/ui-kit](http://localhost:8080/ui-kit) - витрина общих компонентов.
  Включена везде, кроме `APP_ENV=production`: это инструмент разработчика.

```text
internal/web/
  templates/layout.html      общий каркас: шапка, навигация, подвал
  templates/components.html  компоненты: page-header, badge, field, empty-state, error-state, loading
  templates/pages/*.html     страницы: каждая заполняет блок content
  tailwind.css               исходник стилей и классы .card, .btn, .table, .badge, .input
  static/app.css             собранный CSS (генерируется, коммитится)
  static/htmx.min.js         HTMX 2.0.11
```

### Новая страница

1. Создайте `internal/web/templates/pages/<name>.html` с блоком `{{define "content"}}…{{end}}`.
   Собирайте разметку из компонентов и классов витрины `/ui-kit`, а не из своих стилей.
2. Добавьте обработчик и маршрут в `internal/web/web.go`: `h.render(w, r, http.StatusOK, "<name>", "Заголовок", data)`.
3. Если страница нужна в меню, объявите для неё `navItem` рядом с `homeNav` и добавьте в список `nav` в `New`.
4. Пересоберите CSS, если использовали новые классы Tailwind.

### Сборка CSS

`app.css` содержит только классы, найденные в шаблонах. После правки шаблонов или `tailwind.css`:

```bash
make css
```

Команда один раз скачивает Tailwind standalone CLI в `bin/`, проверяет его по sha256 из релиза
и собирает `internal/web/static/app.css`. Готовый файл коммитится вместе с изменениями шаблонов.

## Настройки

Настройки задаются в `.env`. Пример находится в `.env.example`.
Файл `.env` не добавляется в Git.

`DATABASE_URL` формируется Docker Compose из настроек `POSTGRES_USER`,
`POSTGRES_PASSWORD` и `POSTGRES_DB`. Они определены выше строки подключения
в файле настроек. Для значений со специальными символами URL может потребоваться
URL-кодирование при составлении строки подключения.

PostgreSQL доступен приложению по адресу `postgres:5432`, а с компьютера —
по адресу `localhost:${POSTGRES_PORT}`. `POSTGRES_PORT` задаёт порт компьютера;
порт PostgreSQL внутри контейнера остаётся `5432`.

### Запись в справочник через API

Запись навыков и категорий по умолчанию выключена. Чтобы включить её,
задайте случайный секрет в `DICTIONARY_WRITE_TOKEN` в локальном `.env` и запустите:

```powershell
make up
```

Для `POST` и `PATCH` навыков и категорий передавайте тот же секрет в заголовке
`X-Dictionary-Token`. В Postman импортируйте [OpenAPI](api/openapi.yaml), используйте
`http://localhost:8080/api/v1` и задайте токен в настройках авторизации запроса.
Храните значение вне репозитория и передавайте его только в заголовке.

Если переменная пуста, API возвращает `403 dictionary_write_disabled`.
Если запись включена, но заголовок отсутствует или токен неверен, API возвращает
`403 dictionary_token_invalid`. Чтение навыков, категорий и типов фактов доступно без токена.

При прямом запуске Go-сервера передайте `DICTIONARY_WRITE_TOKEN` через окружение
и выполните `make run` из корня репозитория, откуда приложение читает `api/openapi.yaml`.

После правок Go-кода пересоберите только приложение, если база уже подготовлена.

```powershell
docker compose up -d --build --no-deps --wait app
```

Это пропускает повторный seed, который может перезаписать имена категорий,
а также имена и категории системных навыков.

### Agent API

Для подключения внешнего AI-агента (`GET /api/v1/me/growth-context`, `POST /api/v1/evidence/batch`) задайте в `.env` токен с префиксом `scr_` и UUID пользователя-владельца (`AGENT_TOKEN`, `AGENT_USER_ID` и при необходимости `AGENT_SCOPES`). Если `AGENT_TOKEN` пуст, Agent API отвечает `503 unavailable`. Подробное описание и примеры запросов - в [docs/agent-api.md](docs/agent-api.md).


## Метрики

При локальном запуске через `make run` приложение отдаёт метрики на отдельном
адресе `METRICS_ADDR` (по умолчанию `:9090`). С настройками по умолчанию они
доступны по адресу <http://localhost:9090/metrics>.

При запуске через Docker Compose Prometheus собирает метрики приложения с
`http://app:9090/metrics` внутри сети Compose. Чтобы посмотреть их с компьютера,
откройте [интерфейс Prometheus](http://localhost:9090). В этом режиме
`http://localhost:9090/metrics` показывает метрики самого Prometheus.

Собираются:

- HTTP: `screener_http_requests_total`, `screener_http_request_duration_seconds`,
  `screener_http_requests_in_flight` с метками `method`, `route`, `status`
  (`route` — шаблон маршрута chi, без сырых URL и ID);
- пул PostgreSQL (pgxpool): семейство `screener_pgxpool_*`;
- стандартные метрики Go runtime и процесса (`go_*`, `process_*`).

## Миграции

Схема PostgreSQL изменяется через версионируемые SQL-файлы в `migrations/`.
Каждый файл содержит секции `-- +goose Up` для применения и `-- +goose Down`
для отката. Первая миграция создаёт пустую служебную схему `migration_probe`
для проверки механизма. Доменные таблицы будут описаны отдельно в ER-модели
(ТЗ, приложение B).

| Команда | Действие |
| --- | --- |
| `make migrate-up` | Применить ожидающие миграции |
| `make migrate-down` | Откатить последнюю применённую миграцию |
| `make migrate-status` | Показать статус миграций |
| `make migrate-create name=add_example` | Создать версионируемый SQL-файл с секциями Up и Down |
| `make test-migrations` | Проверить цикл up → down → up на отдельной чистой PostgreSQL |

Повторный запуск `make migrate-up` при отсутствии новых миграций оставляет
схему базы и историю миграций без изменений.


## Остановка

```bash
make down
```

Данные PostgreSQL сохраняются в named volume и доступны после повторного `make up`.

## Просмотр логов

```bash
docker compose logs -f app
docker compose logs -f postgres
```

Для выхода из просмотра логов нажмите Ctrl+C.

## Мониторинг

После `make up` откройте [Prometheus](http://localhost:9090). На странице
[Targets](http://localhost:9090/targets) цель `app` должна показывать `UP`.
Prometheus опрашивает `http://app:9090/metrics` в сети Compose каждые 15 секунд.
Приложению нужен `METRICS_ADDR=:9090` в `.env`. Том `prometheus_data` хранит историю за 7 дней.

### Запросы в PromQL

Среднее число HTTP-запросов в секунду за последние 5 минут:

```promql
sum(rate(screener_http_requests_total{job="app"}[5m]))
```

Процент ответов 5xx за последние 5 минут (при нулевом трафике доля не определена):

```promql
100 * (sum(rate(screener_http_requests_total{job="app",status=~"5.."}[5m])) or vector(0))
  / sum(rate(screener_http_requests_total{job="app"}[5m]))
```

p95 длительности HTTP-запросов в секундах за последние 5 минут:

```promql
histogram_quantile(0.95, sum by (le) (rate(screener_http_request_duration_seconds_bucket{job="app"}[5m])))
```

### Проверка алертов

Остановите приложение командой `docker compose stop app`. На странице
[Alerts](http://localhost:9090/alerts) правило `ScreenerAppDown` перейдёт в
`Firing` после минуты непрерывной недоступности. Выполните `docker compose start app`
и дождитесь восстановления цели. Правило `ScreenerHigh5xxRate` срабатывает, если
доля ответов 5xx за скользящее окно 5 минут превышает 5% в течение 2 минут.

Проверки из корня репозитория (для Git Bash на Windows предварительно выполните
`export MSYS_NO_PATHCONV=1`):

```bash
docker compose exec -T prometheus promtool check config /etc/prometheus/prometheus.yml
docker compose exec -T prometheus promtool check rules /etc/prometheus/alerts.yml
docker compose exec -T -w /etc/prometheus/tests prometheus promtool test rules alerts.test.yml
```

## Логирование

Сервис пишет логи в stdout через `log/slog`.

| Переменная | Значения | По умолчанию |
|---|---|---|
| `LOG_LEVEL` | `debug`, `info`, `warn`, `error` | `info` |
| `LOG_FORMAT` | `text`, `json` | `text` |

На каждый HTTP-запрос пишется одна запись access-лога с уровнем `info`. Исключение:
запросы к `/healthz` и `/readyz` (точное совпадение пути) не пишутся, потому что
проверки состояния идут каждые несколько секунд и создают шум.

Пример записи:

```json
{"time":"...","level":"INFO","msg":"http request","method":"GET","route":"/api/v1","status":200,"duration_ms":0.5,"request_id":"test-123"}
```

`route` содержит шаблон маршрута, а не фактический путь. Для неизвестных путей
пишется `unmatched`.

Идентификатор запроса берётся из заголовка `X-Request-ID`, если в нём от 1 до 64
символов `a-z`, `A-Z`, `0-9`, `-`, `_`. Иначе сервис создаёт новый. Идентификатор
возвращается в заголовке ответа и доступен в коде через
`httpmw.RequestIDFromContext(ctx)`.

Паника в обработчике записывается с уровнем `error` вместе со stack trace, клиент
получает `500` и `{"error":"internal server error"}`.

Access-лог не содержит заголовков, тел запросов и query-параметров: в них бывают токены и пароли, а логи доступны более широкому кругу людей и долго хранятся.

Логгер ничего не маскирует автоматически. В своих записях и текстах `panic` не передавайте токены, пароли, заголовок `Authorization` и тела запросов.
