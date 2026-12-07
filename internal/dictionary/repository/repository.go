// Пакет repository реализует хранение словарей в PostgreSQL
package repository

import (
	"errors"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository хранит словари через переданный пул соединений
type Repository struct {
	pool *pgxpool.Pool
}

// New создаёт репозиторий, пулом соединений управляет вызывающий код
func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func mapDatabaseError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}

	switch pgErr.Code {
	case pgerrcode.UniqueViolation: // Нарушение уникальности
		switch pgErr.ConstraintName {
		case "skill_categories_key_unique":
			return model.ErrSkillCategoryKeyAlreadyExists
		case "skill_categories_name_unique":
			return model.ErrSkillCategoryNameAlreadyExists
		case "skills_system_key_unique", "skills_personal_owner_key_unique", "skills_organization_owner_key_unique":
			return model.ErrSkillKeyAlreadyExists
		case "fact_types_key_unique":
			return model.ErrFactTypeKeyAlreadyExists
		case "evidence_signals_skill_description_unique":
			return model.ErrEvidenceSignalAlreadyExists
		}
	case pgerrcode.ForeignKeyViolation: // Нарушение внешнего ключа
		switch pgErr.ConstraintName {
		case "skills_category_id_fkey":
			return model.ErrSkillCategoryNotFound
		case "skills_owner_user_id_fkey", "skills_owner_organization_id_fkey":
			return model.ErrInvalidArgument
		case "evidence_signals_skill_id_fkey":
			return model.ErrSkillNotFound
		}
	case pgerrcode.CheckViolation: // Нарушение проверки
		return model.ErrInvalidArgument
	}
	return err
}
