package repository

import "strings"

// likePattern готовит подстроку для ILIKE, экранируя спецсимволы шаблона.
// SQL-запросы обязаны использовать ESCAPE '\'.
func likePattern(search string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(search) + "%"
}
