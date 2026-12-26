package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Сколько часов хранить большие скачанные файлы (больше 20 МБ Telegram боту обратно не отдаёт,
// и без своей копии кнопки «Обрезать», «Кружком» под ними не работают). 0 - не хранить.
const (
	KeepDefault = 1
	KeepMax     = 30 * 24
)

// KeepChoices: готовые сроки в часах, одни и те же в установщике и в /settings.
var KeepChoices = []int{1, 12, 24, 7 * 24}

var keepRe = regexp.MustCompile(`(?i)^(\d{1,4})\s*(\p{L}*)\.?$`)

// ParseKeep: «48», «12 часов», «3 дня», «2 weeks». Просто число - часы.
func ParseKeep(s string) (int, bool) {
	m := keepRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	u := strings.ToLower(m[2])
	switch {
	case u == "", strings.HasPrefix(u, "ч"), strings.HasPrefix(u, "h"):
	case strings.HasPrefix(u, "д"), strings.HasPrefix(u, "сут"), strings.HasPrefix(u, "d"):
		n *= 24
	case strings.HasPrefix(u, "нед"), strings.HasPrefix(u, "w"):
		n *= 7 * 24
	default:
		return 0, false
	}
	return n, n >= 1 && n <= KeepMax
}

// KeepName: срок словами.
func KeepName(hours int, lang string) string {
	en := lang == "en"
	n, one, few, many, eone, emany := hours, "час", "часа", "часов", "hour", "hours"
	switch {
	case hours <= 0:
		if en {
			return "do not keep"
		}
		return "не хранить"
	case hours%(7*24) == 0:
		n, one, few, many, eone, emany = hours/(7*24), "неделя", "недели", "недель", "week", "weeks"
	case hours%24 == 0 && hours > 24:
		n, one, few, many, eone, emany = hours/24, "день", "дня", "дней", "day", "days"
	}
	w := many
	switch {
	case en && n == 1:
		w = eone
	case en:
		w = emany
	case n%10 == 1 && n%100 != 11:
		w = one
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		w = few
	}
	return fmt.Sprintf("%d %s", n, w)
}
