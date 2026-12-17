// Package seed загружает демо-данные для показа отчёта по навыкам и розы ветров:
// руководителя с командой и заполненный self-assessment программиста demo-dev.
//
// Демо-данные применяются после словарей и шаблонов матриц (#34): треки ссылаются
// на опубликованные версии системных матриц. Повторный запуск идемпотентен:
// все ID детерминированы (ids.go), существующие оценки не перезаписываются.
package seed

import "time"

// Роли пользователей; значения совпадают с CHECK-ограничением миграции.
const (
	RoleEmployee = "employee"
	RoleManager  = "manager"
)

// User описывает демо-пользователя. ManagerKey пуст только у руководителя.
type User struct {
	Key         string
	DisplayName string
	Role        string
	ManagerKey  string
}

// Track связывает пользователя с системной матрицей. WithAssessment включает
// создание заполненного self-assessment за DemoPeriod.
type Track struct {
	UserKey         string
	MatrixKey       string
	CurrentLevelKey string
	TargetLevelKey  string
	WithAssessment  bool
}

// Period — границы отчётного периода, включительно.
type Period struct {
	From time.Time
	To   time.Time
}

// DemoPeriod возвращает квартал, которому принадлежит now: с первого по
// последний день, включительно. Отчёт demo-dev всегда существует за текущий
// квартал — экран отчёта по умолчанию показывает именно его. Повторный seed
// в том же квартале находит assessment по детерминированному ID и не создаёт
// новый; в новом квартале создаётся отчёт нового периода, а не дубль.
func DemoPeriod(now time.Time) Period {
	year, month, _ := now.UTC().Date()
	firstMonth := time.Month((int(month)-1)/3*3 + 1)
	from := time.Date(year, firstMonth, 1, 0, 0, 0, 0, time.UTC)
	return Period{From: from, To: from.AddDate(0, 3, -1)}
}

// users — руководитель и пять сотрудников под ним (demo-dev и ещё четверо).
// Руководитель идёт первым: на него ссылаются manager_id остальных.
var users = []User{
	{Key: "demo-manager", DisplayName: "Демо Руководитель", Role: RoleManager},
	{Key: "demo-dev", DisplayName: "Демо Разработчик", Role: RoleEmployee, ManagerKey: "demo-manager"},
	{Key: "demo-qa", DisplayName: "Демо Тестировщик", Role: RoleEmployee, ManagerKey: "demo-manager"},
	{Key: "demo-backend-2", DisplayName: "Демо Второй Бэкендер", Role: RoleEmployee, ManagerKey: "demo-manager"},
	{Key: "demo-frontend", DisplayName: "Демо Фронтендер", Role: RoleEmployee, ManagerKey: "demo-manager"},
	{Key: "demo-intern", DisplayName: "Демо Стажёр", Role: RoleEmployee, ManagerKey: "demo-manager"},
}

// tracks — треки сотрудников. Заполненный отчёт есть только у demo-dev;
// demo-qa и demo-backend-2 имеют треки без отчётов, у остальных нет и треков.
var tracks = []Track{
	{UserKey: "demo-dev", MatrixKey: "backend", CurrentLevelKey: "e2", TargetLevelKey: "e3", WithAssessment: true},
	{UserKey: "demo-qa", MatrixKey: "qa", CurrentLevelKey: "e1", TargetLevelKey: "e2"},
	{UserKey: "demo-backend-2", MatrixKey: "backend", CurrentLevelKey: "e1", TargetLevelKey: "e2"},
}
