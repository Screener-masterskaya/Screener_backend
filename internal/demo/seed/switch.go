package seed

import (
	"github.com/google/uuid"
)

// SwitchableUsers возвращает пользователей в порядке показа в шапке.
// При загрузке данных в БД руководитель по-прежнему идёт первым.
func SwitchableUsers() []User {
	result := make([]User, 0, 2)
	for _, key := range []string{"demo-dev", "demo-manager"} {
		for _, user := range users {
			if user.Key == key {
				result = append(result, user)
				break
			}
		}
	}
	return result
}

// IsSwitchableUser проверка UUID пользователя
func IsSwitchableUser(id uuid.UUID) bool {
	availableUsers := SwitchableUsers()
	for _, user := range availableUsers {
		if UserID(user.Key) == id {
			return true
		}
	}
	return false
}
