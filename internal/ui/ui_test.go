package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		default:
			msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		}
		nm, _ := m.Update(msg)
		m = nm.(Model)
	}
	return m
}

func TestIntroSkipsToLanguage(t *testing.T) {
	m := New(Options{Lang: "ru", AskLang: true})
	m = press(m, "x")
	if m.scr != scLang {
		t.Fatalf("screen %d", m.scr)
	}
	m = press(m, "2")
	if m.lang != "en" || m.scr != scMenu {
		t.Fatalf("lang %s screen %d", m.lang, m.scr)
	}
	if !strings.Contains(m.viewMenu(), "Install") {
		t.Fatal("menu is not in English")
	}
}

func TestNoLongDash(t *testing.T) {
	m := New(Options{Lang: "ru", NoAnim: true})
	m.w, m.h = 100, 30
	for _, v := range []string{m.viewMenu(), m.viewToken(), m.viewRemove(), m.viewLang()} {
		if strings.Contains(v, "—") {
			t.Fatal("a long dash on screen")
		}
	}
}

func TestTokenIsMasked(t *testing.T) {
	got := maskToken("123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw0")
	if strings.Contains(got, "AAH") || !strings.HasPrefix(got, "123456789:") {
		t.Fatalf("token shown: %s", got)
	}
}

func TestBadTokenStaysOnScreen(t *testing.T) {
	m := New(Options{Lang: "ru", NoAnim: true})
	m.scr = scToken
	m.mode = "install"
	m = press(m, "a", "b", "c", "enter")
	if m.scr != scToken || m.inputErr == "" || m.checking {
		t.Fatalf("a bad token must be caught before asking Telegram: %+v", m.inputErr)
	}
}

func TestAccessAndPeople(t *testing.T) {
	m := New(Options{Lang: "ru", NoAnim: true})
	m.scr = scAccess
	m = press(m, "2")
	if m.scr != scPeople || m.access != "list" {
		t.Fatalf("screen %d access %s", m.scr, m.access)
	}
	m = press(m, "4", "2", "enter")
	if m.inputErr == "" || len(m.people) != 0 {
		t.Fatal("an ID without a note must be refused")
	}
	m.input = []rune("42 Мама")
	m = press(m, "enter")
	if len(m.people) != 1 || m.people[0].Note != "Мама" {
		t.Fatalf("%+v", m.people)
	}
	m = press(m, "enter")
	if m.scr != scConfirm {
		t.Fatal("empty Enter goes on")
	}
	for _, v := range []string{m.viewAccess(), m.viewPeople()} {
		if strings.Contains(v, "—") {
			t.Fatal("a long dash on screen")
		}
	}
}
