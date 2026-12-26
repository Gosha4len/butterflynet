package config

import (
	"strconv"
	"strings"
)

// У каждого в списке свой номер: 1, 2, 3. Номер не меняется и не выдаётся второй раз,
// чтобы после удаления человека под его номером не оказался кто-то другой.

func (s *Settings) nextNo() int {
	for _, p := range s.People {
		s.LastNo = max(s.LastNo, p.No)
	}
	s.LastNo++
	return s.LastNo
}

// numberPeople раздаёт номера тем, у кого их ещё нет (список из старой версии).
func (s *Settings) numberPeople() {
	for i := range s.People {
		if s.People[i].No == 0 {
			s.People[i].No = s.nextNo()
		}
	}
}

func foldName(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.Join(strings.Fields(s), " ")), "ё", "е")
}

// SearchPeople ищет по номеру в списке, по Telegram ID или по части имени.
// Точный номер или ID важнее имени с такими же цифрами.
func (s *Settings) SearchPeople(q string) []Person {
	q = foldName(q)
	num := strings.TrimSpace(strings.TrimLeft(q, "#№"))
	var exact, byName []Person
	n, err := strconv.ParseInt(num, 10, 64)
	for _, p := range s.People {
		if err == nil && n > 0 && (int64(p.No) == n || p.ID == n) {
			exact = append(exact, p)
		}
		if q != "" && strings.Contains(foldName(p.Note), q) {
			byName = append(byName, p)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return byName
}
