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
	s := &Settings{Owner: 42, Allowed: []int64{7}}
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
