package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

const cursorVersion = 1

var errInvalidCursor = errors.New("invalid cursor")

var matrixCursorFilter = filterFingerprint("matrices")

// cursorPayload — содержимое непрозрачного курсора.
// Filter связывает курсор с набором фильтров, Key — ключ сортировки.
type cursorPayload struct {
	Version int    `json:"v"`
	Filter  string `json:"f"`
	Key     string `json:"k"`
	ID      string `json:"i"`
}

func encodeCursor(filter, key string, id uuid.UUID) string {
	payload := cursorPayload{
		Version: cursorVersion,
		Filter:  filter,
		Key:     key,
		ID:      id.String(),
	}
	// Marshaling фиксированной структуры не может вернуть ошибку.
	data, _ := json.Marshal(payload)
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeCursor(raw, filter string) (string, uuid.UUID, error) {
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", uuid.Nil, errInvalidCursor
	}

	var payload cursorPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", uuid.Nil, errInvalidCursor
	}
	if payload.Version != cursorVersion || payload.Filter != filter {
		return "", uuid.Nil, errInvalidCursor
	}
	// Ключ попадает в SQL-сравнение. PostgreSQL не принимает NUL и
	// невалидный UTF-8, поэтому такие курсоры считаем испорченными.
	if payload.Key == "" || !utf8.ValidString(payload.Key) || strings.IndexByte(payload.Key, '\x00') >= 0 {
		return "", uuid.Nil, errInvalidCursor
	}

	id, err := uuid.Parse(payload.ID)
	if err != nil || id == uuid.Nil {
		return "", uuid.Nil, errInvalidCursor
	}
	return payload.Key, id, nil
}

func decodeSkillCursor(raw, filter string) (*model.SkillCursor, error) {
	key, id, err := decodeCursor(raw, filter)
	if err != nil {
		return nil, err
	}

	createdAt, err := time.Parse(time.RFC3339Nano, key)
	if err != nil {
		return nil, errInvalidCursor
	}
	return &model.SkillCursor{CreatedAt: createdAt.UTC(), ID: id}, nil
}

func encodeMatrixCursor(position catalog.Position) (string, error) {
	if position.CreatedAt.IsZero() || position.MatrixID == uuid.Nil {
		return "", errInvalidCursor
	}
	key, err := position.CreatedAt.UTC().MarshalText()
	if err != nil {
		return "", err
	}
	return encodeCursor(matrixCursorFilter, string(key), position.MatrixID), nil
}

func decodeMatrixCursor(raw string) (catalog.Position, error) {
	key, id, err := decodeCursor(raw, matrixCursorFilter)
	if err != nil {
		return catalog.Position{}, err
	}
	createdAt, err := time.Parse(time.RFC3339Nano, key)
	if err != nil {
		return catalog.Position{}, errInvalidCursor
	}
	position := catalog.Position{CreatedAt: createdAt.UTC(), MatrixID: id}
	// Matrix cursors retain their strict canonical representation check.
	canonical, err := encodeMatrixCursor(position)
	if err != nil || canonical != raw {
		return catalog.Position{}, errInvalidCursor
	}
	return position, nil
}

// filterFingerprint стабильно связывает курсор с фильтрами запроса.
func filterFingerprint(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)[:16])
}
