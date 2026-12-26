package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"
)

// Приглашения: хозяин создаёт ссылку, по ней может войти один человек.
// В файле лежит только отпечаток кода (SHA-256): из settings.json рабочую ссылку не достать.

const (
	InviteLife = 24 * time.Hour // столько живёт сама ссылка, если по ней никто не вошёл
	InviteMax  = 20             // столько ссылок может ждать сразу
)

// AccessDays: на сколько дней дать доступ, 0 - навсегда.
var AccessDays = []int{1, 7, 30, 0}

type Invite struct {
	Hash  string `json:"hash"`
	Note  string `json:"note"`
	Days  int    `json:"days"`  // срок доступа с момента входа, 0 - навсегда
	Until int64  `json:"until"` // до какого времени работает ссылка
}

// ID - короткое имя приглашения для кнопки «отозвать». Войти по нему нельзя.
func (i Invite) ID() string { return i.Hash[:min(len(i.Hash), 12)] }

func inviteHash(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

func untilDays(days int, now time.Time) int64 {
	if days <= 0 {
		return 0
	}
	return now.Add(time.Duration(days) * 24 * time.Hour).Unix()
}

// Active: срок доступа ещё не вышел.
func (p Person) Active(now time.Time) bool { return p.Until == 0 || now.Unix() < p.Until }

// Find возвращает человека из списка, даже если его срок вышел.
func (s *Settings) Find(id int64) (Person, bool) {
	for _, p := range s.People {
		if p.ID == id {
			return p, true
		}
	}
	return Person{}, false
}

// SetTerm даёт человеку доступ на days дней с этой минуты, 0 - навсегда.
func (s *Settings) SetTerm(id int64, days int, now time.Time) {
	for i := range s.People {
		if s.People[i].ID == id {
			s.People[i].Until = untilDays(days, now)
		}
	}
}

// DropInvites убирает ссылки, у которых вышло время.
func (s *Settings) DropInvites(now time.Time) {
	s.Invites = slices.DeleteFunc(s.Invites, func(i Invite) bool { return now.Unix() >= i.Until })
}

// NewInvite создаёт приглашение и возвращает код для ссылки. Код больше нигде не хранится.
func (s *Settings) NewInvite(note string, days int, now time.Time) (string, Invite, bool) {
	s.DropInvites(now)
	if len(s.Invites) >= InviteMax {
		return "", Invite{}, false
	}
	code := rand.Text() // не меньше 128 случайных бит, только буквы и цифры
	inv := Invite{Hash: inviteHash(code), Note: note, Days: days, Until: now.Add(InviteLife).Unix()}
	s.Invites = append(s.Invites, inv)
	return code, inv, true
}

func (s *Settings) RevokeInvite(id string) {
	s.Invites = slices.DeleteFunc(s.Invites, func(i Invite) bool { return i.ID() == id })
}

// FindInvite: действующее приглашение с этим кодом. При доступе «только я» ссылки не работают.
func (s *Settings) FindInvite(code string, now time.Time) (Invite, bool) {
	if s.Access == AccessOwner || code == "" {
		return Invite{}, false
	}
	h := inviteHash(code)
	for _, i := range s.Invites {
		if i.Hash == h && now.Unix() < i.Until {
			return i, true
		}
	}
	return Invite{}, false
}

// Redeem впускает человека по коду и сразу сжигает приглашение.
func (s *Settings) Redeem(code string, id int64, now time.Time) (Person, bool) {
	inv, ok := s.FindInvite(code, now)
	if !ok || !s.AddPerson(id, inv.Note) {
		return Person{}, false
	}
	s.SetTerm(id, inv.Days, now)
	s.RevokeInvite(inv.ID())
	return s.Find(id)
}
