package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

const cursorVersion = 1

var errInvalidCursor = errors.New("invalid cursor")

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
	if payload.Version != cursorVersion || payload.Filter != filter || payload.Key == "" {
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

// filterFingerprint стабильно связывает курсор с фильтрами запроса.
func filterFingerprint(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)[:16])
}
