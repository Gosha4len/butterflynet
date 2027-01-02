package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOldListGetsNumbers(t *testing.T) {
	s := &Settings{Owner: 1, Access: AccessList, People: []Person{{ID: 5, Note: "A"}, {ID: 6, Note: "B"}}}
	s.Defaults()
	if s.People[0].No != 1 || s.People[1].No != 2 || !s.Can(5) {
		t.Fatalf("%+v", s.People)
	}
	s.RemovePerson(6)
	s.AddPerson(7, "C")
	if s.People[1].No != 3 {
		t.Fatalf("%+v", s.People)
	}
}

// Убрали человека - его номера не остаётся нигде, а место по ссылке остаётся занятым.
func TestRemoveForgets(t *testing.T) {
	s := &Settings{Owner: 1, Langs: map[int64]string{77777: "en", 8: "ru"}, Invites: []Invite{{Hash: "h", Max: 2, By: []int64{77777, 8}}}}
	s.AddPerson(77777, "Аня")
	s.AddPerson(8, "Боря")
	old := s.Invites[0].By
	s.RemovePerson(77777)
	data, _ := json.Marshal(s)
	if strings.Contains(string(data), "77777") || len(s.Invites[0].By) != 2 || s.Langs[8] != "ru" {
		t.Errorf("%s", data)
	}
	if old[0] != 77777 {
		t.Error("a shared copy was changed")
	}
}
