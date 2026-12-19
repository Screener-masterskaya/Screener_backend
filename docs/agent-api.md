# Agent API: руководство для внешнего AI-агента

Agent API позволяет внешнему агенту прочитать матрицу компетенций и существующие факты пользователя (`GET /api/v1/me/growth-context`), а затем отправить пакет подтверждений навыков за квартал (`POST /api/v1/evidence/batch`).

Агентский токен **не** открывает оценки (`assessment`), готовность (`readiness`), гэпы (`gaps`) и не может менять матрицу или подтверждать оценки. Все загруженные факты создаются со статусом `suggested`.

---

## 1. Как получить и настроить токен

В MVP токен и его владелец задаются на сервере через переменные окружения и передаются клиентом в заголовке `Authorization: Bearer <token>`:

- `AGENT_TOKEN` - секретный токен с обязательным префиксом `scr_` (например, `scr_dev_agent_token_123`).
- `AGENT_USER_ID` - UUID пользователя-владельца токена (обязателен, когда задан `AGENT_TOKEN`).
- Если `AGENT_TOKEN` не задан (пустой), оба эндпоинта отвечают `503 Service Unavailable` (`unavailable`).
- `AGENT_SCOPES` (необязательно) - список разрешений через запятую. Если переменная не задана, выдаются все три; если задана пустой строкой, все разрешения отключены:
  - `matrix:read` и `evidence:read` - требуются для `GET /api/v1/me/growth-context`
  - `evidence:write` - требуется для `POST /api/v1/evidence/batch`

---

## 2. Как прочитать контекст роста

```bash
curl -sS -X GET "http://localhost:8080/api/v1/me/growth-context?period=2026-Q3&limit=50" \
  -H "Authorization: Bearer scr_your_token"
```

**Параметры query (все необязательные):**
- `user_matrix_id` (UUID) - ID трека. Если у пользователя один активный трек, выбирается автоматически. Если несколько - сервер вернёт `422` со списком `available_tracks`, и нужно повторить запрос с выбранным `user_matrix_id`.
- `period` (`YYYY-Q[1-4]`, например `2026-Q3`) - фильтрует только массив `evidence.items` (пересекающиеся периоды). Матрица, навыки, требования, сигналы и типы фактов возвращаются целиком.
- `limit` (по умолчанию `50`, максимум `200`) - размер страницы фактов. Значения больше `200` ограничиваются `200`.
- `cursor` - непрозрачный `next_cursor` из предыдущего ответа при тех же фильтрах и треке.

**Что пригодится для следующего шага:**
- `user_matrix_id` - ID трека (если в батче будут сопоставления `matches`).
- `fact_types[].key` - допустимые ключи типов фактов (например, `pull-request`).
- `requirements[]` - для сопоставления с требованием скопируйте `id` (в `requirement_id`), `override_id` и `override_revision`.
- `skills[]` - для сопоставления с навыком используйте `key` (в `skill_key`) и/или `id` (в `skill_id`).
- `evidence.items[]` - уже сохранённые факты пользователя (по ним можно не дублировать старые источники).

---

## 3. Как прислать пакет фактов

Обязательно передайте уникальный заголовок `Idempotency-Key` (строка 1-255 символов). При сетевом сбое повторите **точно такой же** запрос с тем же `Idempotency-Key` - сервер вернёт сохранённый ответ с заголовком `Idempotent-Replayed: true` (ключ хранится 24 часа).

Лимиты запроса: **до 100 элементов** в `items` и **до 1 МБ** размер тела.

```bash
curl -sS -X POST "http://localhost:8080/api/v1/evidence/batch" \
  -H "Authorization: Bearer scr_your_token" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: 5d1f6a0e-8c3b-4f7a-b2e9-0c4d7a1e9b36" \
  -d '{
    "period": "2026-Q3",
    "user_matrix_id": "0193b1d0-6f4e-7c2a-9b31-000000000002",
    "items": [
      {
        "external_id": "github:company/repo:pr:123",
        "title": "Implemented circuit breaker for payment client",
        "description": "Added timeouts, retries and fallback metrics",
        "fact_type": "pull-request",
        "source": "github",
        "source_url": "https://github.com/company/repo/pull/123",
        "matches": [
          {
            "requirement_id": "0193b1d0-6f4e-7c2a-9b31-000000000010",
            "override_id": null,
            "override_revision": null,
            "confidence": 0.92,
            "reason": "PR adds fault-tolerance mechanisms directly matching the requirement."
          }
        ]
      }
    ]
  }'
```

**Правила заполнения:**
- `period` - один квартал на весь батч (`YYYY-Q[1-4]`).
- `external_id` - обязателен для каждого элемента, формат `<source>:<id>` (префикс должен совпадать с `source`).
- `matches[]`:
  - при `requirement_id` **обязательно** передавайте оба поля `override_id` и `override_revision` (даже если оба `null` - это означает исходный критерий без личной правки);
  - `confidence` от `0` до `1`, `reason` непустой;
  - если сопоставлений нет, передайте `"matches": []` (тогда `user_matrix_id` можно не указывать).

**Формат ответа `200 OK`:**
Каждый элемент `items[]` обрабатывается отдельно и возвращает свой статус:
- `created` + `evidence_id` - факт создан со статусом `suggested`.
- `duplicate` + `evidence_id` - у пользователя уже есть факт с таким `external_id`.
- `invalid` + `errors[]` - элемент не прошёл проверку (пути ошибок указывают на индекс элемента, например `items[2].matches[0].skill_key`; остальные элементы батча при этом сохраняются).

---

## 4. Возможные ошибки

Все ошибки возвращаются в формате `application/problem+json` с полями `type`, `title`, `status`, `code`, `request_id` и заголовком `X-Request-ID`.

| HTTP | `code` | Причина и что делать |
|---|---|---|
| `400` | `bad_request` | Невалидный UUID/число в query, невалидный JSON или слишком длинный `Idempotency-Key`. |
| `400` | `idempotency_key_required` | Не передан заголовок `Idempotency-Key` в `POST /api/v1/evidence/batch`. |
| `401` | `unauthenticated` | Отсутствует или неверный Bearer-токен (или нет префикса `scr_`). Содержит заголовок `WWW-Authenticate: Bearer`. |
| `403` | `insufficient_scope` | У токена не хватает нужного scope (`matrix:read`, `evidence:read` или `evidence:write`). |
| `404` | `not_found` | Нет активного трека, указанный `user_matrix_id` недоступен или архивирован. |
| `409` | `idempotency_in_progress` | Запрос с тем же `Idempotency-Key` и телом ещё выполняется. Повторите после паузы из заголовка `Retry-After`. |
| `413` | `payload_too_large` | Тело запроса превышает 1 МБ. Разбейте батч на части. |
| `422` | `validation_failed` | Невалидные параметры (`period`, `limit < 1`), более 100 элементов в батче, или нужно выбрать трек из `available_tracks`. |
| `422` | `invalid_cursor` | Испорченный `cursor` или изменились фильтры (`user_matrix_id`, `period`). Начните пагинацию без курсора. |
| `422` | `idempotency_key_reused` | Тот же `Idempotency-Key` использован с другим телом запроса. Сгенерируйте новый ключ. |
| `503` | `unavailable` | `AGENT_TOKEN` не настроен на сервере или хранилище фактов ещё не готово. |

Ошибки на уровне отдельного элемента внутри `200 OK` (`status: "invalid"`):
- `stale_criterion` - критерий требования изменился (обновите контекст через `GET /api/v1/me/growth-context` и отправьте с новым `Idempotency-Key`).
- `ambiguous_skill_key` - несколько навыков в версии имеют одинаковый `skill_key` (передайте также `skill_id` из контекста).
- `unknown_key` - указан несуществующий `fact_type` из словаря типов фактов.
