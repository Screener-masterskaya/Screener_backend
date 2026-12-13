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

// demoPeriod — фиксированный квартал демо-отчёта. Неэкспортируемая переменная:
// снаружи период доступен только по значению через DemoPeriod, поэтому
// идемпотентность нельзя случайно сломать перезаписью.
var demoPeriod = Period{
	From: time.Date(2026, time.October, 1, 0, 0, 0, 0, time.UTC),
	To:   time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC),
}

// DemoPeriod возвращает фиксированный квартал демо-отчёта. Фиксация нужна для
// идемпотентности: повторный seed в любой день находит тот же assessment
// по детерминированному ID и не создаёт новый.
func DemoPeriod() Period {
	return demoPeriod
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
