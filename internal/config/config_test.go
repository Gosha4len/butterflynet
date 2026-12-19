package config

import (
	"path/filepath"
	"testing"
)

func TestLooksLikeToken(t *testing.T) {
	good := "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw0"
	for _, s := range []string{good} {
		if !LooksLikeToken(s) {
			t.Errorf("good token refused: %s", s)
		}
	}
	for _, s := range []string{"", "abc", "123:short", "12345678:AAH dqTcvCH1vGWJxfSeofSAs0K5PALDsaw0", "abc123456:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw0"} {
		if LooksLikeToken(s) {
			t.Errorf("bad token accepted: %q", s)
		}
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s", "settings.json")
	s := &Settings{Owner: 42, Allowed: []int64{7}} // the old format must turn into a list
	s.Defaults()
	if err := SaveSettings(p, s); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSettings(p)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Can(42) || !got.Can(7) || got.Can(8) || got.Can(0) {
		t.Fatalf("access is wrong: %+v", got)
	}
	if got.Lang != "ru" || got.MaxP != 1080 {
		t.Fatalf("defaults: %+v", got)
	}
}

func TestTokenFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "token")
	tok := "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw0"
	if err := WriteToken(p, tok); err != nil {
		t.Fatal(err)
	}
	got, err := ReadToken(p)
	if err != nil || got != tok {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAccessModes(t *testing.T) {
	s := &Settings{Owner: 1}
	s.Defaults()
	if s.Access != AccessOwner || s.Can(2) || !s.Can(1) {
		t.Fatalf("default must be owner only: %+v", s)
	}
	s.AddPerson(2, "Mom")
	s.AddPerson(2, "Mother")
	if len(s.People) != 1 || s.People[0].Note != "Mother" {
		t.Fatalf("adding twice must update the note: %+v", s.People)
	}
	if s.Can(2) {
		t.Fatal("the list must not work in owner-only mode")
	}
	s.Access = AccessList
	if !s.Can(2) || s.Can(3) {
		t.Fatal("list mode")
	}
	s.Access = AccessAll
	if !s.Can(3) || s.Can(0) {
		t.Fatal("everyone mode")
	}
	if s.AddPerson(1, "me") {
		t.Fatal("the owner is not added to the list")
	}
	s.RemovePerson(2)
	if len(s.People) != 0 {
		t.Fatal("remove")
	}
}

func TestParsePerson(t *testing.T) {
	p, ok := ParsePerson("  123456789   Мама Света ")
	if !ok || p.ID != 123456789 || p.Note != "Мама Света" {
		t.Fatalf("%+v %v", p, ok)
	}
	if _, ok := ParsePerson("Мама 123"); ok {
		t.Fatal("the ID goes first")
	}
	if p, ok := ParsePerson("42"); !ok || p.Note != "" {
		t.Fatal("a note may be empty")
	}
}
