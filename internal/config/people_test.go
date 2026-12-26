package config

import "testing"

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
