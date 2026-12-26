package config

import "testing"

func TestParseKeep(t *testing.T) {
	for in, want := range map[string]int{"48": 48, "6 часов": 6, "1 час": 1, "3 дня": 72, "2 недели": 336, "2w": 336, "5 days": 120, "сутки": 0, "31 день": 0, "0": 0, "3 года": 0, "": 0} {
		got, ok := ParseKeep(in)
		if (want > 0) != ok || (ok && got != want) {
			t.Errorf("%q: %d %v, want %d", in, got, ok, want)
		}
	}
	for h, want := range map[int]string{0: "не хранить", 1: "1 час", 3: "3 часа", 12: "12 часов", 24: "24 часа", 72: "3 дня", 168: "1 неделя", 240: "10 дней"} {
		if got := KeepName(h, "ru"); got != want {
			t.Errorf("%d: %q, want %q", h, got, want)
		}
	}
	if KeepName(168, "en") != "1 week" || KeepName(12, "en") != "12 hours" {
		t.Error("en")
	}
}
