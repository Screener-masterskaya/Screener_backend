package seed

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// namespace делает ID демо-данных детерминированными (UUID v5), как у системных
// шаблонов матриц. Никогда не менять: повторный seed находит "те же" записи
// по этим ID, а критерий приёмки требует стабильных ID между запусками.
var namespace = uuid.MustParse("2f4c9a6e-7b1d-4e5a-9c3f-8a6d0b2e4f71")

// UserID — стабильный ID демо-пользователя по его ключу ("demo-dev" и т.д.).
func UserID(userKey string) uuid.UUID {
	return uuid.NewSHA1(namespace, []byte("user/"+userKey))
}

// TrackID — стабильный ID трека пользователя по матрице.
func TrackID(userKey, matrixKey string) uuid.UUID {
	return uuid.NewSHA1(namespace, []byte("track/"+userKey+"/"+matrixKey))
}

// AssessmentID — стабильный ID self-assessment пользователя за период.
func AssessmentID(userKey, matrixKey string, from, to time.Time) uuid.UUID {
	return uuid.NewSHA1(namespace, fmt.Appendf(nil, "assessment/%s/%s/%s/%s",
		userKey, matrixKey, from.Format(time.DateOnly), to.Format(time.DateOnly)))
}
