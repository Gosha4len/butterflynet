package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"
)

// Приглашения: хозяин создаёт ссылку и выбирает, сколько она живёт и сколько человек по ней войдёт.
// В файле лежит только отпечаток кода (SHA-256): из settings.json рабочую ссылку не достать.

const (
	InviteMax  = 20                  // столько ссылок может ждать сразу
	InviteKeep = 90 * 24 * time.Hour // столько помним недействующую ссылку, чтобы ответить опоздавшему
)

// AccessDays: на сколько дней дать доступ, 0 - навсегда.
var AccessDays = []int{1, 7, 30, 0}

// Что можно выбрать для самой ссылки: сколько часов живёт и сколько человек впустит.
var (
	LinkHours  = []int{1, 24, 72, 168}
	LinkPeople = []int{1, 3, 5, 10}
)

type Invite struct {
	Hash  string `json:"hash"`
	Note  string `json:"note"`
	Days  int    `json:"days"`  // срок доступа с момента входа, 0 - навсегда
	Until int64  `json:"until"` // до какого времени работает ссылка

	Max int     `json:"max,omitempty"` // сколько человек впустит, 0 - одного (ссылки старых версий)
	By  []int64 `json:"by,omitempty"`  // кто уже вошёл
}

func (i Invite) Limit() int { return max(i.Max, 1) }

// Live: по ссылке ещё можно войти.
func (i Invite) Live(now time.Time) bool { return now.Unix() < i.Until && len(i.By) < i.Limit() }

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

// LiveInvites: ссылки, по которым ещё можно войти.
func (s *Settings) LiveInvites(now time.Time) []Invite {
	var live []Invite
	for _, i := range s.Invites {
		if i.Live(now) {
			live = append(live, i)
		}
	}
	return live
}

// dropInvites забывает совсем старые ссылки.
func (s *Settings) dropInvites(now time.Time) {
	s.Invites = slices.DeleteFunc(s.Invites, func(i Invite) bool { return now.Unix() >= i.Until+int64(InviteKeep/time.Second) })
}

// NewInvite создаёт приглашение и возвращает код для ссылки. Код больше нигде не хранится.
func (s *Settings) NewInvite(note string, days, hours, people int, now time.Time) (string, Invite, bool) {
	s.dropInvites(now)
	if len(s.LiveInvites(now)) >= InviteMax {
		return "", Invite{}, false
	}
	code := rand.Text() // не меньше 128 случайных бит, только буквы и цифры
	inv := Invite{Hash: inviteHash(code), Note: note, Days: days, Until: now.Add(time.Duration(hours) * time.Hour).Unix(), Max: people}
	s.Invites = append(s.Invites, inv)
	return code, inv, true
}

// RevokeInvite гасит ссылку. Сама запись остаётся, чтобы ответить тому, кто по ней придёт.
func (s *Settings) RevokeInvite(id string, now time.Time) {
	for k := range s.Invites {
		if s.Invites[k].ID() == id && s.Invites[k].Live(now) {
			s.Invites[k].Until = now.Unix()
		}
	}
}

// DeadInvite: этот код выдавал хозяин, но войти по нему уже нельзя.
func (s *Settings) DeadInvite(code string, now time.Time) bool {
	if s.Access == AccessOwner || code == "" {
		return false
	}
	h := inviteHash(code)
	return slices.ContainsFunc(s.Invites, func(i Invite) bool { return i.Hash == h && !i.Live(now) })
}

// FindInvite: действующее приглашение с этим кодом. При доступе «только я» ссылки не работают.
func (s *Settings) FindInvite(code string, now time.Time) (Invite, bool) {
	if s.Access == AccessOwner || code == "" {
		return Invite{}, false
	}
	h := inviteHash(code)
	for _, i := range s.Invites {
		if i.Hash == h && i.Live(now) {
			return i, true
		}
	}
	return Invite{}, false
}

// Redeem впускает человека по коду и отмечает его в ссылке. Второй раз тот же человек по ней не войдёт,
// иначе ссылкой на нескольких можно было бы без конца продлевать себе доступ.
func (s *Settings) Redeem(code string, id int64, name string, now time.Time) (Person, bool) {
	inv, ok := s.FindInvite(code, now)
	if !ok || slices.Contains(inv.By, id) {
		return Person{}, false
	}
	note := inv.Note
	if inv.Limit() > 1 && name != "" { // имя ссылки одно на всех, поэтому добавляем имя из Telegram
		note += ": " + name
	}
	if !s.AddPerson(id, note) {
		return Person{}, false
	}
	s.SetTerm(id, inv.Days, now)
	for k := range s.Invites {
		if s.Invites[k].Hash == inv.Hash {
			s.Invites[k].By = append(slices.Clone(inv.By), id)
			if !s.Invites[k].Live(now) {
				s.Invites[k].Until = now.Unix()
			}
		}
	}
	return s.Find(id)
}
