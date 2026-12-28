# Соглашения REST API

Правила обязательны для всех эндпоинтов `/api/v1`, включая Agent API (#26).
Основание: ТЗ, п. 17, 23, 28 и приложение A. Изменения правил — через PR в этот документ.

**Область действия.** Только публичный API под `/api/v1`. Служебные эндпоинты сюда не входят и живут
по своим правилам: пробы `/healthz` и `/readyz` (формат задан в `internal/health`) и метрики Prometheus
на отдельном адресе `METRICS_ADDR`.

## Кратко

| Тема | Решение |
|---|---|
| Ошибки | RFC 9457 `application/problem+json` + стабильный `code` + `errors[]` для валидации |
| Пагинация | Cursor: `?limit=&cursor=` → `{items, next_cursor}`, limit 50 по умолчанию, максимум 200 |
| Версии | Префикс `/api/v1`; добавлять можно, удалять и менять нельзя |
| Идемпотентность | `Idempotency-Key` обязателен на `POST /evidence/batch`, хранится 24 часа |
| Именование | JSON и query в `snake_case`, пути в `kebab-case`, даты RFC 3339 UTC |
| Аутентификация | `Authorization: Bearer <token>`; agent token со scopes из п. 17 |
| OpenAPI | Spec-first: `api/openapi.yaml`, код генерирует `oapi-codegen` (strict server, chi) |

---

## 1. Формат ошибок

Все ошибки `/api/v1` отдаются как [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) Problem Details
с `Content-Type: application/problem+json`. К стандартным полям добавлены расширения:

| Поле | Обязательно | Назначение |
|---|---|---|
| `type` | да | URI проблемы: `/problems/` + `code` в kebab-case |
| `title` | да | Короткое описание типа проблемы для человека |
| `status` | да | HTTP-статус, дублирует код ответа |
| `detail` | нет | Описание конкретного случая для человека |
| `instance` | нет | Путь запроса |
| `code` | да | **Стабильный машинный код.** Клиенты и агенты ветвятся по нему, а не по тексту |
| `request_id` | да | Совпадает с заголовком `X-Request-ID`, чтобы найти запрос в логах |
| `errors` | нет | Список ошибок валидации полей |

Пример ошибки валидации:

```http
POST /api/v1/evidence HTTP/1.1
Content-Type: application/json

{"title": "", "fact_type": "architecture-decision", "period": "2026-Q5"}
```

```http
HTTP/1.1 422 Unprocessable Content
Content-Type: application/problem+json
X-Request-ID: 7f3c2a9e-1b4d-4c8e-9a51-2e6d0b8f4c13

{
  "type": "/problems/validation-failed",
  "title": "Request validation failed",
  "status": 422,
  "code": "validation_failed",
  "request_id": "7f3c2a9e-1b4d-4c8e-9a51-2e6d0b8f4c13",
  "errors": [
    {"field": "title", "code": "required", "message": "title must not be empty"},
    {"field": "period", "code": "invalid_format", "message": "expected YYYY-Qn, got 2026-Q5"}
  ]
}
```

`errors[].field` указывает путь в теле запроса: `title`, `items[2].fact_type`, `matches[0].confidence`.

### Каталог кодов

| HTTP | `code` | Когда |
|---|---|---|
| 400 | `bad_request` | Тело не парсится как JSON, неверный тип параметра |
| 400 | `idempotency_key_required` | Нет `Idempotency-Key` там, где он обязателен |
| 401 | `unauthenticated` | Нет токена, токен неверный или истёк |
| 403 | `insufficient_scope` | Токену не хватает scope; нужный scope в `detail` |
| 403 | `forbidden` | Роль пользователя не позволяет действие |
| 403 | `dictionary_write_disabled` | Запись в справочник отключена, потому что `DICTIONARY_WRITE_TOKEN` не задан или пуст |
| 403 | `dictionary_token_invalid` | Заголовок `X-Dictionary-Token` отсутствует или содержит неверный токен |
| 404 | `not_found` | Ресурса нет **или** он чужой и приватный (не раскрываем существование) |
| 409 | `conflict` | Нарушена уникальность или инвариант, например правка опубликованной версии |
| 409 | `idempotency_in_progress` | Запрос с этим ключом ещё выполняется |
| 413 | `payload_too_large` | Тело больше лимита |
| 422 | `validation_failed` | Тело синтаксически верно, но значения недопустимы |
| 422 | `idempotency_key_reused` | Тот же ключ с другим телом запроса |
| 422 | `invalid_cursor` | Курсор испорчен или не подходит к фильтрам |
| 500 | `internal` | Внутренняя ошибка; без деталей, только `request_id` |
| 503 | `unavailable` | Зависимость недоступна, можно повторить позже |

Новые коды добавляются в этот каталог. Код, однажды выпущенный в `v1`, не переименовывается.

> **Расхождение с текущим кодом.** Сейчас в main не всё отвечает problem+json:
> `httpmw.Recovery` при панике отдаёт `{"error":"internal server error"}` как `application/json`,
> а 404 и 405 от chi приходят как `text/plain`. Перевод паники и 404/405 на problem+json —
> отдельная задача; до неё эти ответы не считаются частью контракта.

---

## 2. Пагинация

Списки пагинируются курсором. Offset не используется: на больших таблицах он медленный, а при вставках
во время листания пропускает или дублирует записи.

| Параметр | По умолчанию | Правило |
|---|---|---|
| `limit` | 50 | 1–200; больше 200 урезается до 200, меньше 1 — `422 validation_failed` |
| `cursor` | нет | Непрозрачная строка из `next_cursor`; клиент её не разбирает |

```http
GET /api/v1/evidence?limit=2&status=accepted HTTP/1.1
```

```http
HTTP/1.1 200 OK
Content-Type: application/json

{
  "items": [
    {"id": "0193a7c2-...", "title": "Migration billing-service", "created_at": "2026-09-14T10:21:07Z"},
    {"id": "0193a7b9-...", "title": "ADR: outbox pattern", "created_at": "2026-09-12T08:03:55Z"}
  ],
  "next_cursor": "eyJjIjoiMjAyNi0wOS0xMlQwODowMzo1NVoiLCJpIjoiMDE5M2E3YjktLi4uIn0"
}
```

- Последняя страница: `"next_cursor": null`.
- Курсор — base64url от ключа сортировки и `id` последнего элемента. Сортировка всегда стабильная
  и заканчивается на `id`: по умолчанию `created_at DESC, id DESC`.
- Курсор привязан к фильтрам. Если фильтры изменились, а курсор старый, ответ — `422 invalid_cursor`.
- Общее количество (`total`) не возвращается: `COUNT(*)` на каждой странице дорогой.
  Если экрану нужен счётчик, это отдельный эндпоинт.
- Словари тоже пагинируются, чтобы клиенты работали со всеми списками одинаково.

---

## 3. Версионирование

Все публичные пути начинаются с `/api/v1` (ТЗ, п. 23).

**Не ломает контракт** (остаёмся в `v1`):
- новый эндпоинт, новый необязательный параметр запроса;
- новое поле в ответе;
- новый код ошибки;
- новое значение enum в ответе.

**Ломает контракт** (нужен `v2` или отдельный эндпоинт):
- удаление или переименование поля, параметра, эндпоинта;
- смена типа или формата поля;
- новое обязательное поле в запросе;
- смена смысла существующего значения или кода ошибки.

Пример: в ответ `GET /api/v1/skills/{id}` добавили поле `signals_count`. Старый клиент его не знает
и просто игнорирует — `v1` не меняется:

```json
{"id": "0193...", "key": "system-design", "name": "System Design", "active": true, "signals_count": 7}
```

А переименование `name` → `title` сломало бы всех, кто читает `name`, поэтому так делать в `v1` нельзя.

Клиенты обязаны **игнорировать неизвестные поля** и терпимо относиться к неизвестным значениям enum.
Устаревающий эндпоинт помечается в OpenAPI `deprecated: true` и заголовками `Deprecation` и `Sunset`.

---

## 4. Идемпотентность

Повтор запроса не должен создавать дублей: агент может упасть по таймауту и отправить батч ещё раз (ТЗ, п. 17).
Защита двухуровневая:

| Механизм | Защищает от |
|---|---|
| Заголовок `Idempotency-Key` | Повтора **того же HTTP-запроса** (сетевые ретраи) |
| Поле `external_id` у Evidence | Повторной загрузки **того же факта** в другом запросе, например квартал перезалили через неделю |

### Правила `Idempotency-Key`

- **Обязателен** на `POST /api/v1/evidence/batch`. Без него — `400 idempotency_key_required`.
- **Поддерживается** на остальных `POST`, создающих ресурсы. На `GET`, `PUT`, `DELETE` не нужен: они идемпотентны сами.
- Значение: строка до 255 символов, рекомендуется UUID.
- Ключ уникален в пределах владельца токена. Хранится **24 часа**: агенты ретраят в пределах минут,
  а повторную загрузку через дни ловит `external_id`, поэтому дольше хранить ключи незачем.
- Сервер сохраняет отпечаток запроса (метод, путь, SHA-256 тела) и итоговый ответ.

| Ситуация | Ответ |
|---|---|
| Первый запрос | Обычная обработка, ответ сохраняется |
| Повтор, то же тело, первый уже завершён | Сохранённый ответ + заголовок `Idempotent-Replayed: true` |
| Повтор, пока первый ещё выполняется | `409 idempotency_in_progress` + `Retry-After` |
| Тот же ключ, другое тело | `422 idempotency_key_reused` |
| Первый запрос завершился `5xx` | Ответ не сохраняется, повтор выполняется заново |

```http
POST /api/v1/evidence/batch HTTP/1.1
Authorization: Bearer scr_9f2c...
Idempotency-Key: 5d1f6a0e-8c3b-4f7a-b2e9-0c4d7a1e9b36
Content-Type: application/json

{
  "period": "2026-Q3",
  "items": [
    {"external_id": "github:company/repo:pr:123", "title": "Спроектировал event-driven migration", "fact_type": "architecture-decision", "source": "github", "matches": [{"skill_key": "system-design", "confidence": 0.94, "reason": "..."}]},
    {"external_id": "github:company/repo:pr:98", "title": "Ревью outbox", "fact_type": "code-review", "source": "github", "matches": []},
    {"external_id": "jira:BILL-77", "title": "Ускорил отчёт", "fact_type": "speedup", "source": "jira", "matches": []}
  ]
}
```

```http
HTTP/1.1 200 OK
Content-Type: application/json

{
  "items": [
    {"external_id": "github:company/repo:pr:123", "status": "created", "evidence_id": "0193b1d0-..."},
    {"external_id": "github:company/repo:pr:98", "status": "duplicate", "evidence_id": "0193a002-..."},
    {"external_id": "jira:BILL-77", "status": "invalid", "errors": [
      {"field": "items[2].fact_type", "code": "unknown_key", "message": "fact type 'speedup' does not exist"}
    ]}
  ]
}
```

- Батч обрабатывается **поэлементно**: невалидный item не валит остальные, ответ `200` со статусом каждого.
- `duplicate` означает, что Evidence с таким `external_id` у пользователя уже есть; возвращается его `evidence_id`.
  Уникальность — пара `(user_id, external_id)`. Источник отдельно в ключ не входит: он уже закодирован
  в самом `external_id` в формате `<source>:<id>` (`github:company/repo:pr:123`, `jira:BILL-77`, приложение A ТЗ).
- Лимит батча: **до 100 элементов и до 1 МБ**. Квартал одного человека — это десятки фактов, лимит берётся с запасом.
  Если фактов больше, агент делит их на несколько батчей с разными `Idempotency-Key`; дубли между ними отсекает `external_id`.
- Весь запрос отклоняется (`422`), только если он невалиден целиком: нет `items`, больше 100 элементов, неверный `period`.

---

## 5. Именование и форматы

| Что | Правило | Пример |
|---|---|---|
| Поля JSON | `snake_case` | `source_url`, `current_level_id` |
| Query-параметры | `snake_case` | `?fact_type=code-review&period_from=2026-07-01` |
| Пути | существительные во мн. числе, `kebab-case` | `/user-matrices`, `/fact-types` |
| Действия, не CRUD | глагол подресурсом, `POST` | `POST /matrices/{id}/fork`, `POST /matrices/{id}/versions/{vid}/publish` |
| ID | UUID (v7 — сортируется по времени, есть `uuidv7()` в PostgreSQL 18) | `"0193b1d0-6f4e-7c2a-9b31-..."` |
| Стабильные ключи словарей | `key` в `kebab-case`, неизменяем (ТЗ, п. 8) | `"skill_key": "system-design"` |
| Enum | строки в `snake_case` | `"status": "not_applicable"` |
| Дата и время | RFC 3339, всегда UTC с `Z` | `"2026-09-14T10:21:07Z"` |
| Дата без времени | `YYYY-MM-DD` | `"period_from": "2026-07-01"` |
| Период | `"YYYY-Qn"` либо пара `period_from` / `period_to` | `"2026-Q3"` |
| Веса, проценты, confidence | числа, не строки, в диапазоне `0..1` | `"weight": 0.35`, `"confidence": 0.94` |
| Пустые значения | поле присутствует со значением `null`, а не пропадает | `"description": null` |

Период `"2026-Q3"` во входных данных разворачивается в `period_from: 2026-07-01`, `period_to: 2026-09-30`.
В ответах всегда возвращаются обе даты, а `period` — если период совпадает с кварталом.

---

## 6. Аутентификация и авторизация

Единый механизм для фронтенда и агентов:

```http
Authorization: Bearer <token>
```

| Тип токена | Как выглядит | Права |
|---|---|---|
| Пользовательский | выдаётся при входе | по роли пользователя в организации (п. 7) |
| Agent token | префикс `scr_`, выдаётся пользователем | только scopes из п. 17 |

После внедрения входа фронтенд будет передавать пользовательский токен в `Authorization: Bearer`.
Выдачу и формат токена определяет модуль auth.

**Демо-сессия.** До внедрения входа владельца отчёта определяет cookie `screener_demo`
(`HttpOnly`, `SameSite=Lax`, срок действия 30 дней). Если действующей cookie нет, при открытии
главной страницы или обращении к API отчёта сервис создаёт нового демо-пользователя и выдаёт cookie.
После очистки cookie прежние отчёты остаются у исходного владельца.

Scopes agent token (ТЗ, п. 17): `matrix:read`, `evidence:read`, `evidence:write`, `assessment:read`.
По умолчанию **нет** `matrix:write` и `assessment:confirm`. Каждая операция в OpenAPI объявляет нужные scopes
в `security`.

- Токен показывается пользователю **один раз**, в БД хранится только хеш. Выдача и отзыв пишутся в AuditLog (п. 25).
- Префикс `scr_` нужен, чтобы секрет-сканеры (GitHub secret scanning и др.) находили утёкшие токены.

```http
GET /api/v1/me/growth-context HTTP/1.1
Authorization: Bearer scr_9f2c...
```

```http
HTTP/1.1 403 Forbidden
Content-Type: application/problem+json

{
  "type": "/problems/insufficient-scope",
  "title": "Token lacks required scope",
  "status": 403,
  "code": "insufficient_scope",
  "detail": "required scope: matrix:read",
  "request_id": "a81e..."
}
```

Без токена или с неверным токеном — `401 unauthenticated` и заголовок `WWW-Authenticate: Bearer`.

В демо-контуре публичные операции `GET /api/v1/matrices` и `GET /api/v1/matrices/{id}`
доступны без токена и возвращают только действующие опубликованные версии
неархивированных системных матриц с видимостью `public`.

---

## 7. OpenAPI и генерация кода

- **Spec-first**: сначала меняется `api/openapi.yaml`, потом код. Контракт — это спека, а не Go-структуры.
- Версия спеки: **OpenAPI 3.0.3** — её полностью поддерживает генератор.
- Генератор: [`oapi-codegen`](https://github.com/oapi-codegen/oapi-codegen) v2, режим `strict-server` + `chi-server` + модели.
  - Подходит к уже выбранному роутеру chi.
  - Strict server генерирует типизированные запросы и ответы на каждый статус: вернуть ответ не по спеке не скомпилируется.
- Версия генератора фиксируется в `go.mod` директивой `tool`, запуск — `go tool oapi-codegen` через `make gen`.
- Сгенерированный код коммитится. CI запускает `make gen` и падает, если появился diff.
- Линтер спеки (`make lint-api`) — выбирается в #26.

Предлагаемая раскладка:

```text
api/
  openapi.yaml          # единая спека
  oapi-codegen.yaml     # конфиг генератора
internal/api/gen/       # сгенерированный код, руками не правится
```

Если спека станет большой, её можно разбить на файлы по модулям через `$ref` и собирать в один бандл.

---

## 8. Общие правила HTTP

| Ситуация | Ответ |
|---|---|
| Создание ресурса | `201 Created` + заголовок `Location` + тело ресурса |
| Действие без тела ответа | `204 No Content` |
| Частичное обновление | `PATCH` с семантикой JSON Merge Patch (RFC 7396) |
| «Удаление» используемых записей | не удаляем физически: `PATCH {"active": false}` (ТЗ, п. 8) |
| Деактивированные записи в списках | скрыты по умолчанию, видны с `?active=false` или `?active=any` |
| Корреляция | каждый ответ несёт `X-Request-ID`; входящий принимается, если это 1–64 символа `[A-Za-z0-9_-]`, иначе генерируется новый (`internal/httpmw`) |
| Формат тела | `application/json; charset=utf-8`; ошибки — `application/problem+json` |
| Лимит тела | 1 МБ по умолчанию, иначе `413 payload_too_large` |

Пример создания:

```http
POST /api/v1/matrices HTTP/1.1
Authorization: Bearer <token>
Content-Type: application/json

{"name": "Backend Engineer", "scope": "personal", "visibility": "private"}
```

```http
HTTP/1.1 201 Created
Location: /api/v1/matrices/0193c4e1-...
X-Request-ID: 3b9f...
Content-Type: application/json

{"id": "0193c4e1-...", "name": "Backend Engineer", "scope": "personal", "visibility": "private",
 "status": "draft", "description": null, "created_at": "2026-11-29T09:12:44Z", "updated_at": "2026-11-29T09:12:44Z"}
```

Пример деактивации:

```http
PATCH /api/v1/skills/0193a1f0-... HTTP/1.1
Content-Type: application/merge-patch+json

{"active": false}
```

```http
HTTP/1.1 200 OK
Content-Type: application/json

{"id": "0193a1f0-...", "key": "jquery", "name": "jQuery", "active": false, "updated_at": "2026-11-29T09:15:02Z"}
```

### Конкурентное редактирование

Оптимистичная блокировка (`ETag` / `If-Match`) в `v1` не вводится: при одновременной правке черновика
побеждает последняя запись. Опубликованные версии матриц неизменяемы (ТЗ, п. 10), поэтому потерять
можно только правку черновика. Если понадобится, необязательный `If-Match` добавляется без смены версии API.
