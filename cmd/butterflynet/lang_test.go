package main

import "testing"

// A person whose system speaks neither language, or says nothing, gets English.
func TestSystemLang(t *testing.T) {
	for _, c := range []struct{ all, lang, want string }{
		{"", "ru_RU.UTF-8", "ru"},
		{"", "en_US.UTF-8", "en"},
		{"", "ko_KR.UTF-8", "en"},
		{"en_GB.UTF-8", "ru_RU.UTF-8", "en"},
		{"C.UTF-8", "ru_RU.UTF-8", "ru"},
	} {
		t.Setenv("LC_ALL", c.all)
		t.Setenv("LC_MESSAGES", "")
		t.Setenv("LANG", c.lang)
		if got := systemLang(); got != c.want {
			t.Errorf("LC_ALL=%q LANG=%q: %s, want %s", c.all, c.lang, got, c.want)
		}
	}
	for tag, want := range map[string]string{"": "en", "ru-RU": "ru", "ru": "ru", "run": "en", "de-DE": "en"} {
		if got := known(tag); got != want {
			t.Errorf("%q: %s, want %s", tag, got, want)
		}
	}
}

func TestPickLangAsked(t *testing.T) {
	t.Setenv("LANG", "ru_RU.UTF-8")
	t.Setenv("BUTTERFLYNET_LANG", "en")
	if got := pickLang(); got != "en" {
		t.Fatal(got)
	}
}
