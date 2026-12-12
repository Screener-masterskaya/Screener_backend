package service

import (
	"context"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

// Repository описывает операции хранения словарей, необходимые сервисному слою
// Входные данные проверяются сервисом перед обращением к репозиторию
// Чтение по ID и ключу и список сигналов не ограничиваются активностью навыка
// ID создаваемых записей заполняются БД и возвращаются через INSERT RETURNING
// CreatedAt и UpdatedAt предусмотрены только у Skill
// Деактивация предусмотрена только для навыка, сохраняет связи и не обновляет даты повторно
// Уникальность ключа навыка учитывает активные и неактивные записи
// Ключ навыка записывается только при создании и не изменяется другими операциями
// Изменяемые поля явно перечисляются в SQL реализации
// Неизменяемость ключа обеспечивается приложением и запрещающим триггером в БД
// Доменные ошибки могут быть обёрнуты и проверяются через errors.Is
// Остальные ошибки, включая отмену контекста, должны сохранять исходную причину
type Repository interface {
	// CreateSkill сохраняет новый навык и возвращает запись с заполненными ID и датами
	// ID генерируется БД при вставке и возвращается через INSERT RETURNING
	// При создании CreatedAt и UpdatedAt совпадают, Active берётся из params
	// Ключ должен быть свободен в пределах Scope и владельца, включая неактивные записи
	// При занятом ключе возвращается model.ErrSkillKeyAlreadyExists
	CreateSkill(ctx context.Context, params model.CreateSkillParams) (model.Skill, error)

	// GetSkillByID возвращает навык по ID, включая неактивные записи
	// При отсутствии записи возвращается model.ErrSkillNotFound
	GetSkillByID(ctx context.Context, id uuid.UUID) (model.Skill, error)

	// GetSkillByKey возвращает навык по точному сочетанию ключа, области и владельца
	// Для system ownerID равен nil и оба поля владельца записи должны быть пустыми
	// Для personal ownerID сравнивается с OwnerUserID, для organization с OwnerOrganizationID
	// Поиск включает неактивные записи и не подставляет другую область или владельца
	// При отсутствии записи возвращается model.ErrSkillNotFound
	GetSkillByKey(ctx context.Context, key string, scope model.Scope, ownerID *uuid.UUID) (model.Skill, error)

	// UpdateSkill заменяет название, описание и категорию существующего навыка
	// Операция разрешена для активных и неактивных навыков, остальные поля сохраняются
	// При фактическом изменении обновляется UpdatedAt, при совпадении полей дата сохраняется
	// При отсутствии навыка возвращается model.ErrSkillNotFound
	// При отсутствии категории возвращается model.ErrSkillCategoryNotFound
	UpdateSkill(ctx context.Context, id uuid.UUID, params model.UpdateSkillParams) (model.Skill, error)

	// PatchSkill применяет переданные поля одним обновлением
	PatchSkill(ctx context.Context, id uuid.UUID, params model.PatchSkillParams) (model.Skill, error)

	// DeactivateSkill устанавливает Active в false и обновляет UpdatedAt, сохраняя остальные поля и связи
	// Повторная деактивация существующего неактивного навыка успешна и не меняет запись
	// При отсутствии записи возвращается model.ErrSkillNotFound
	DeactivateSkill(ctx context.Context, id uuid.UUID) error

	// CreateSkillCategory сохраняет категорию с постоянным глобально уникальным ключом
	// При занятом ключе возвращается model.ErrSkillCategoryKeyAlreadyExists
	// При занятом названии возвращается model.ErrSkillCategoryNameAlreadyExists
	CreateSkillCategory(ctx context.Context, params model.CreateSkillCategoryParams) (model.SkillCategory, error)

	// GetSkillCategoryByID возвращает категорию или model.ErrSkillCategoryNotFound
	GetSkillCategoryByID(ctx context.Context, id uuid.UUID) (model.SkillCategory, error)

	// UpdateSkillCategory меняет название категории и сохраняет её ключ
	UpdateSkillCategory(ctx context.Context, id uuid.UUID, name string) (model.SkillCategory, error)

	// CreateFactType возвращает созданный тип факта или model.ErrFactTypeKeyAlreadyExists
	CreateFactType(ctx context.Context, params model.CreateFactTypeParams) (model.FactType, error)

	// GetFactTypeByID возвращает тип факта или model.ErrFactTypeNotFound
	GetFactTypeByID(ctx context.Context, id uuid.UUID) (model.FactType, error)

	// GetFactTypeByKey ищет точный ключ и возвращает тип факта или model.ErrFactTypeNotFound
	GetFactTypeByKey(ctx context.Context, key string) (model.FactType, error)

	// CreateEvidenceSignal проверяет активность навыка и сохраняет сигнал в одной транзакции
	// Блокировка строки навыка удерживается до фиксации вставки и согласует её с деактивацией
	// Возвращает model.ErrSkillNotFound, model.ErrSkillInactive или model.ErrEvidenceSignalAlreadyExists
	CreateEvidenceSignal(ctx context.Context, params model.CreateEvidenceSignalParams) (model.EvidenceSignal, error)

	// GetEvidenceSignalByID возвращает сигнал или model.ErrEvidenceSignalNotFound
	GetEvidenceSignalByID(ctx context.Context, id uuid.UUID) (model.EvidenceSignal, error)

	// ListEvidenceSignalsBySkillID возвращает сигналы навыка по возрастанию ID
	// Существование навыка проверяет сервис, активность не ограничивает чтение
	// При отсутствии сигналов возвращается пустой список без ошибки
	ListEvidenceSignalsBySkillID(ctx context.Context, skillID uuid.UUID) ([]model.EvidenceSignal, error)

	// ListSkills возвращает страницу системных навыков по курсору и фильтрам
	// Порядок стабильный: created_at DESC, id DESC; Limit задаёт размер страницы
	// В MVP выборка всегда ограничена scope = 'system'
	ListSkills(ctx context.Context, params model.ListSkillsParams) (model.SkillPage, error)

	// ListSkillCategories возвращает страницу категорий по курсору и поиску
	// Порядок стабильный: key ASC, id ASC
	ListSkillCategories(ctx context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error)

	// ListFactTypes возвращает страницу типов фактов по курсору и поиску
	// Порядок стабильный: key ASC, id ASC
	ListFactTypes(ctx context.Context, params model.ListFactTypesParams) (model.FactTypePage, error)
}
