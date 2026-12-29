# Readiness policy MVP

**Статус** - черновик.
**Задача** - [#24](https://github.com/Screener-masterskaya/Screener_backend/issues/24).

## 1. Назначение

Документ задаёт, как считается готовность пользователя к целевому уровню матрицы и список его пробелов (ТЗ, п. 19). Простое среднее оценок не подходит: нужно учитывать веса, `required`, `critical` и N/A.

Расчёт - отдельная domain policy. Она не обращается к хранилищу и не знает про HTTP: все данные получает на вход и возвращает результат. Это позволяет позже добавить другие стратегии.

## 2. Термины и входные данные

Считаются только требования (`LevelRequirement`) целевого уровня. Требования нижних уровней в расчёт не входят.

| Объект | Что нужно расчёту |
|---|---|
| `CompetencyGroup` | идентификатор, вес |
| `MatrixSkill` | идентификатор, группа, вес, `active` |
| `LevelRequirement` | идентификатор, навык, вес, `required`, `critical` |
| Оценка требования | состояние; степень выполнения для `assessed`; reason для `not_applicable` |

`required` у `MatrixSkill` расчёт не использует: на статус влияет только `required` требования. `Evidence` в расчёте не участвует.

| Состояние оценки | Значение |
|---|---|
| `assessed` | Есть действующая оценка |
| `not_assessed` | Оценки нет |
| `needs_review` | Сохранённый ответ устарел или некорректен (раздел 5) |
| `not_applicable` | N/A с обязательным reason |

Выбор снимка `Assessment` и определение устаревшей оценки - задача вызывающего кода. Policy получает готовое состояние и не сравнивает тексты требований.

## 3. Выполнение одного требования

Policy получает степень выполнения требования - число от 0 до 1, где 1 означает «выполнено полностью».

Score - целое число от 0 до 4 (шкала [#23](https://github.com/Screener-masterskaya/Screener_backend/issues/23)). Перевод в степень выполнения - отдельный шаг до вызова policy: `min(score / passing_score, 1)`. Проходной балл `passing_score` - настраиваемый параметр от 1 до 4, по умолчанию 3. Score вне шкалы - ошибка входных данных.

| Score | Степень выполнения при `passing_score` = 3 |
|---|---|
| 0 | 0 |
| 1 | 1/3 |
| 2 | 2/3 |
| 3 | 1 |
| 4 | 1 |

Степень выполнения учитывается только в состоянии `assessed`. Для `not_assessed` и `needs_review` она равна 0, `not_applicable` в расчёте не участвует (раздел 5).

Вес вне диапазона от 0 до 1, а в состоянии `assessed` и такая степень выполнения - ошибка входных данных: значение не обрезается и не исправляется.

## 4. Сложение по весам

Готовность считается как взвешенное среднее в три шага. Веса и готовность - числа в диапазоне от 0 до 1 ([соглашения REST API](api-conventions.md), §5).

1. Навык: сумма (вес требования × степень выполнения) / сумма весов требований.
2. Группа: сумма (вес `MatrixSkill` × готовность навыка) / сумма весов навыков.
3. Профиль: сумма (вес группы × готовность группы) / сумма весов групп.

Сумма весов не обязана равняться 1: деление на сумму весов приводит результат к диапазону от 0 до 1.

Агрегация идёт по уровням, а не по общему списку требований, чтобы число требований в группе не меняло её долю в профиле.

Вес группы обязателен и в обычном, и в составном профиле: у новой группы он по умолчанию равен 1, это обеспечивает модуль матриц. Policy не делает исключения для профилей без заданных весов: вес 0 всегда означает «не влияет на процент».

Степень выполнения требования определяется в разделе 3. Участие требований, навыков и групп в расчёте, в том числе случай нулевой суммы весов, описано в разделе 5.

## 5. N/A, неоценённые и устаревшие требования

| Случай | Участие в расчёте |
|---|---|
| Действующая отметка N/A | Исключается из числителя и знаменателя (ТЗ, п. 11) |
| `MatrixSkill.active = false` | Навык не участвует ([#22](https://github.com/Screener-masterskaya/Screener_backend/issues/22), черновик) |
| Требование без оценки (не N/A) | Степень выполнения 0, остаётся в знаменателе, помечается «не оценено» |
| Действующий критерий отличается от сохранённого в снимке | Прежний балл или N/A требует пересмотра. Степень выполнения 0, требование входит в знаменатель и помечается «нужен пересмотр» |
| Сохранённый балл или статус некорректен | Степень выполнения 0, требование входит в знаменатель и помечается «нужен пересмотр». Расчёт остальных требований продолжается |
| Элемент с весом 0 | На процент не влияет |

Причина N/A относится к формулировке, по которой требование оценивали. Для изменённого критерия применимость проверяется заново. [Жизненный цикл оценки, §4](evidence-assessment-lifecycle.md#4-assessment)

Пустой узел - навык или группа, где после исключений не осталось ни одного участника или сумма весов равна 0. Пустой узел исключается из расчёта уровнем выше, его доля распределяется между остальными пропорционально их весам.

Если пуст весь профиль, процент не считается: возвращается `null`, а статус определяется по разделу 6. Это допустимая ситуация, а не ошибка.

Почему так:

- Неоценённое и устаревшее требование считается за 0, чтобы пропуск трудного требования или правка текста не повышали готовность. Пометки отличают эти случаи от низкой оценки.
- Пустой узел не считается ни за 0, ни за 1: человек не должен терять или получать проценты за то, что к нему не относится.

## 6. Required, critical и статус Ready

**Gap** - требование целевого уровня у активного навыка со степенью выполнения меньше 1, в том числе неоценённое и устаревшее. Требование с N/A не является gap. Веса на это не влияют: gap остаётся в результате, даже если его навык или группа выпали из расчёта процента из-за нулевых весов.

**Critical gap** - gap по требованию с `critical`. Любой critical gap не даёт получить статус `ready` при любом проценте.

| Случай | Правило |
|---|---|
| `required`, степень выполнения 0 (в том числе `not_assessed` и `needs_review`) | Не даёт получить `ready` при любом проценте |
| `required`, степень выполнения больше 0, но меньше 1 | Обычный gap, на статус не влияет |
| `required` или `critical` с весом 0 | Блокирует по тем же правилам: вес влияет на процент, признаки - на статус |
| `required` с N/A | Не блокирует |
| `critical` с N/A | Не блокирует, но выводится в результате вместе с reason |

Правило вида «достаточно выполнить любое одно из нескольких требований» в MVP не поддерживается.

Порог Ready - параметр policy, значение по умолчанию 0.8. С порогом сравнивается неокруглённый процент по правилу «больше или равно» с допуском `1e-9`: дроби в `float64` неточны, и значение ровно на пороге не должно его проваливать. Округление применяется только при отображении.

| Статус | Когда |
|---|---|
| `ready` | Процент не ниже порога и нет блокирующих gap |
| `not_ready` | Процент ниже порога, или есть блокирующий gap, даже если процента нет |
| `nothing_to_assess` | Процента нет (пуст весь профиль, раздел 5) и нет блокирующих gap |

Блокирующий gap - любой critical gap или gap по `required` со степенью выполнения 0. Отдельного статуса для блокировки нет: причину показывают элементы `gaps` с `blocks_ready` (раздел 7).

## 7. Результат расчёта

| Поле | Содержимое |
|---|---|
| `percent` | Общая готовность от 0 до 1 без округления; `null`, если считать нечего |
| `status` | `ready`, `not_ready` или `nothing_to_assess` (раздел 6) |
| `groups` | Для каждой группы: идентификатор, вес, `percent` (`null` для пустой группы) |
| `gaps` | Для каждого gap: требование, навык, степень выполнения, `reason`, `critical`, `required`, `blocks_ready` |
| `critical_not_applicable` | Требования с `critical`, помеченные N/A: требование, навык, reason |

| `reason` | Когда |
|---|---|
| `partial` | Оценено, степень выполнения меньше 1, в том числе 0 |
| `not_assessed` | Оценки нет |
| `needs_review` | Сохранённый ответ устарел или некорректен |

Critical gaps - это элементы `gaps` с признаком `critical`, отдельный список расчёт не ведёт. Разбивка по навыкам в MVP не возвращается.

Навыки с `active = false` не попадают ни в расчёт, ни в `gaps`, ни в `critical_not_applicable`.

## 8. Интерфейс domain policy

Пакет - `internal/readiness`. Он не импортирует хранилище и HTTP. `context.Context` не передаётся: расчёт не выполняет ввод-вывод. JSON-тегов у типов нет, преобразование в формат API - задача транспортного слоя.

```go
package readiness

// Policy evaluates readiness for a target level.
type Policy interface {
	Evaluate(in Input) (Result, error)
}

// Input holds the requirements of one target level, grouped as in the matrix.
type Input struct {
	Groups []Group
}

// Group is a competency group.
type Group struct {
	ID     string
	Weight float64
	Skills []Skill
}

// Skill is a matrix skill within a group.
type Skill struct {
	ID           string
	Weight       float64
	Inactive     bool
	Requirements []Requirement
}

// Requirement is a level requirement together with its assessment.
type Requirement struct {
	ID         string
	Weight     float64
	Required   bool
	Critical   bool
	State      State
	Fulfilment float64 // used only when State is StateAssessed
	NAReason   string  // mandatory when State is StateNotApplicable
}

// State is the assessment state of a requirement.
type State string

const (
	StateAssessed      State = "assessed"
	StateNotAssessed   State = "not_assessed"
	StateNeedsReview   State = "needs_review"
	StateNotApplicable State = "not_applicable"
)

// Result is the outcome of an evaluation.
type Result struct {
	Percent               *float64 // nil when no percentage can be computed
	Status                Status
	Groups                []GroupResult
	Gaps                  []Gap
	CriticalNotApplicable []NotApplicable
}

// Status is the overall readiness status.
type Status string

const (
	StatusReady           Status = "ready"
	StatusNotReady        Status = "not_ready"
	StatusNothingToAssess Status = "nothing_to_assess"
)

// GroupResult is the readiness of one competency group.
type GroupResult struct {
	ID      string
	Weight  float64
	Percent *float64 // nil for an empty group
}

// Gap is an applicable requirement that is not fully met.
type Gap struct {
	RequirementID string
	SkillID       string
	Fulfilment    float64
	Reason        GapReason
	Critical      bool
	Required      bool
	BlocksReady   bool
}

// GapReason explains why a requirement is a gap.
type GapReason string

const (
	GapPartial     GapReason = "partial"
	GapNotAssessed GapReason = "not_assessed"
	GapNeedsReview GapReason = "needs_review"
)

// NotApplicable is a critical requirement marked as not applicable.
type NotApplicable struct {
	RequirementID string
	SkillID       string
	Reason        string
}
```

Реализация взвешенного среднего и перевод оценки:

```go
const (
	DefaultThreshold    = 0.8
	DefaultPassingScore = 3
)

// ErrInvalidInput reports input that cannot be evaluated.
var ErrInvalidInput = errors.New("invalid readiness input")

// Weighted is the MVP policy.
type Weighted struct {
	threshold float64
}

// NewWeighted returns a Weighted policy with the given Ready threshold.
func NewWeighted(threshold float64) (*Weighted, error)

// Fulfilment converts a 0-4 score to a fulfilment between 0 and 1.
func Fulfilment(score, passingScore int) (float64, error)
```

Ошибки оборачивают `ErrInvalidInput` через `%w`. Проверяются все элементы входа, в том числе внутри неактивных навыков. Входные данные неверны, если:

- вес или степень выполнения в состоянии `assessed` вне диапазона от 0 до 1 или не является числом;
- состояние оценки неизвестно;
- у `not_applicable` пустой reason;
- score вне диапазона от 0 до 4 или `passing_score` вне диапазона от 1 до 4;
- порог вне диапазона от 0 до 1.

Порядок `Groups`, `Gaps` и `CriticalNotApplicable` в результате повторяет порядок входных данных.

Поле называется `Inactive`, а не `Active`, чтобы незаполненное значение не исключало навык из расчёта. Оно соответствует `MatrixSkill.active = false`.

## 9. Примеры

Каждый пример - строка будущего table-driven теста: имя, вход и ожидаемый результат.

- Порог 0.8. `w` - вес, `f` - степень выполнения.
- Если не сказано иное, состояние `assessed`, навык активен, `required` и `critical` не стоят.
- Проценты в тестах сравниваются с допуском `1e-9`, в таблицах округлены до четырёх знаков.
- Gap записан как `id: f, reason, blocks`, где `blocks` - значение `BlocksReady`.
- `CNA` - `CriticalNotApplicable`. Если поле не названо, список пуст.
- Остальные поля результата берутся из входа без изменений: `SkillID`, `Critical` и `Required` у gap, `SkillID` и `Reason` в `CNA`, `ID` и `Weight` группы.

### 9.1. `weighted_with_not_applicable`

Вход: группа `g1` (w=1), навык `s1` (w=1): `r1` (w=0.75, f=1), `r2` (w=0.25, f=0), `r3` (w=0.5, `not_applicable`, reason `no on-call rotation`).

| percent | status | groups | gaps |
|---|---|---|---|
| 0.75 | `not_ready` | `g1`=0.75 | `r2: 0, partial, false` |

Простое среднее по `r1` и `r2` дало бы 0.5. Если бы `r3` считалось за 0, а не исключалось, тоже получилось бы 0.5.

### 9.2. `blocking_gap_without_percent`

Вход: `g1` (w=1), `s1` (w=1): `r1` (w=0, `not_assessed`, `critical`).

| percent | status | groups | gaps |
|---|---|---|---|
| `null` | `not_ready` | `g1`=`null` | `r1: 0, not_assessed, true` |

Считать процент не из чего, но критичное требование не выполнено.

### 9.3. `critical_gap_blocks_high_percent`

Вход: `g1` (w=1), `s1` (w=1): `r1` (w=0.9, f=1), `r2` (w=0.1, f=2/3, `critical`).

| percent | status | groups | gaps |
|---|---|---|---|
| 0.9667 | `not_ready` | `g1`=0.9667 | `r2: 2/3, partial, true` |

### 9.4. `required_needs_review_blocks`

Вход: `g1` (w=1), `s1` (w=1): `r1` (w=0.9, f=1), `r2` (w=0.1, `needs_review`, `required`).

| percent | status | groups | gaps |
|---|---|---|---|
| 0.9 | `not_ready` | `g1`=0.9 | `r2: 0, needs_review, true` |

### 9.5. `exactly_threshold_with_float_error`

Вход: `g1` (w=1), `s1` (w=1): `r1` (w=0.7, f=1), `r2` (w=0.3, f=1/3, `required`).

| percent | status | groups | gaps |
|---|---|---|---|
| 0.8 | `ready` | `g1`=0.8 | `r2: 1/3, partial, false` |

В `float64` результат может получиться `0.7999999999999999`: пример проверяет допуск при сравнении с порогом. Частично выполненное `required` не блокирует.

### 9.6. `zero_weights`

Вход: `g1` (w=1):

- `s1` (w=1): `r1` (w=1, f=1), `r2` (w=0, f=0, `critical`);
- `s2` (w=1): `r3` (w=0, `not_assessed`).

| percent | status | groups | gaps |
|---|---|---|---|
| 1 | `not_ready` | `g1`=1 | `r2: 0, partial, true`; `r3: 0, not_assessed, false` |

`s2` с нулевой суммой весов выпадает из процента, но его gap остаётся. `critical` с весом 0 блокирует.

### 9.7. `empty_group_excluded`

Вход:

- `g1` (w=0.5), `s1` (w=1): `r1` (w=1, f=1);
- `g2` (w=0.5), `s2` (w=1): `r2` (w=1, `not_applicable`, reason `no mobile apps`, `critical`).

| percent | status | groups | gaps | CNA |
|---|---|---|---|---|
| 1 | `ready` | `g1`=1, `g2`=`null` | нет | `r2` |

### 9.8. `fullstack_group_weights`

Вход: в каждой группе один навык (w=1) с одним требованием (w=1). Веса групп - из ТЗ, п. 12.

| Группа | w | Навык | Требование | f |
|---|---|---|---|---|
| `backend` | 0.35 | `s_be` | `r_be` | 1 |
| `frontend` | 0.35 | `s_fe` | `r_fe` | 1/3 |
| `core` | 0.20 | `s_core` | `r_core` | 1 |
| `delivery` | 0.10 | `s_dl` | `r_dl` | 2/3 |

| percent | status | groups | gaps |
|---|---|---|---|
| 0.7333 | `not_ready` | 1, 0.3333, 1, 0.6667 | `r_fe: 1/3, partial, false`; `r_dl: 2/3, partial, false` |

При равных весах групп получилось бы 0.75.

### 9.9. `nothing_to_assess`

Вход: `g1` (w=1):

- `s1` (w=1): `r1` (w=1, `not_applicable`, reason `role has no such duty`, `critical`);
- `s2` (w=1, `Inactive`): `r2` (w=1, f=0, `critical`).

| percent | status | groups | gaps | CNA |
|---|---|---|---|---|
| `null` | `nothing_to_assess` | `g1`=`null` | нет | `r1` |

### 9.10. `weight_out_of_range`

Вход: `g1` (w=1), `s1` (w=1): `r1` (w=1.5, f=1).

Ожидается ошибка, для которой `errors.Is(err, ErrInvalidInput)` истинно.

## 10. Открытые вопросы и согласование с #21, #22, #23

### Принято в черновике, подтвердить на ревью

- Считаются только требования целевого уровня (раздел 2).
- Требование без оценки считается за 0 (раздел 5).
- Устаревшая оценка считается за 0 с пометкой «нужен пересмотр» (раздел 5).
- `critical` с N/A не блокирует `ready` (раздел 6).
- Порог Ready по умолчанию 0.8: значение не из ТЗ (раздел 6).
- Проходной балл по умолчанию 3: в #23 не зафиксирован (раздел 3).
- `required` с нулевым выполнением блокирует `ready`: ТЗ не описывает действие признака (раздел 6).
- Правило «любое одно из нескольких требований» не входит в MVP (раздел 6).
- Блокирующий gap даёт `not_ready`, даже если процента нет (раздел 6).
- Вес группы обязателен, у новой группы по умолчанию 1 (раздел 4).

### Согласовано в обсуждении

- [#23](https://github.com/Screener-masterskaya/Screener_backend/issues/23): шкала score 0-4, проходной балл не фиксируется, `Evidence` на readiness не влияет.
- [#22](https://github.com/Screener-masterskaya/Screener_backend/issues/22): несколько требований на навык и уровень, пустой набор без процента, устаревшая оценка не учитывается без пересмотра.
- [#21](https://github.com/Screener-masterskaya/Screener_backend/issues/21), черновик ER-модели: вес у `CompetencyGroup`, несколько `LevelRequirement` на пару `MatrixSkill` и уровень, причина N/A в `AssessmentItem.na_reason`.

### Согласовать

| С кем | Вопрос |
|---|---|
| [#23](https://github.com/Screener-masterskaya/Screener_backend/issues/23) | Названия баллов 0-4 и согласие с проходным баллом 3 |
| [#21](https://github.com/Screener-masterskaya/Screener_backend/issues/21) | Согласие с действием `required` и `critical` на статус; нужен ли расчёту `required` у `MatrixSkill` |
| [#21](https://github.com/Screener-masterskaya/Screener_backend/issues/21), [#22](https://github.com/Screener-masterskaya/Screener_backend/issues/22) | Вес `CompetencyGroup` обязателен, по умолчанию 1 |
