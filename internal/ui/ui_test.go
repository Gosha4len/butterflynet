package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Gosha4len/butterflynet/internal/app"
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

// Where to write is said after an installation or a failure, not after a removal.
func TestContact(t *testing.T) {
	m := New(Options{Lang: "ru", NoAnim: true})
	m.scr = scResult
	for mode, want := range map[string]bool{"install": true, "update": false, "remove": false} {
		if m.mode = mode; (m.Contact() != "") != want {
			t.Errorf("%s: %q", mode, m.Contact())
		}
	}
	if m.err = errors.New("x"); m.Contact() == "" {
		t.Error("nothing said after a failure")
	}
}

// Enter in the language window takes the language the intro spoke.
func TestLanguageCursorFollowsTheSystem(t *testing.T) {
	for _, lang := range []string{"ru", "en"} {
		m := press(New(Options{Lang: lang, AskLang: true}), "x")
		if m = press(m, "enter"); m.lang != lang {
			t.Errorf("%s became %s", lang, m.lang)
		}
	}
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
	for _, v := range []string{m.viewMenu(), m.viewToken(), m.viewRemove(), m.viewLang(), m.viewKey()} {
		if strings.Contains(v, "\u2014") {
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
	if m.scr != scKeep {
		t.Fatal("empty Enter goes on")
	}
	for _, v := range []string{m.viewAccess(), m.viewPeople()} {
		if strings.Contains(v, "\u2014") {
			t.Fatal("a long dash on screen")
		}
	}
}

func TestMenuOffersUpdate(t *testing.T) {
	old := app.Version
	defer func() { app.Version = old }()
	app.Version = "v0.1.2"
	m := Model{lang: "ru", scr: scMenu, w: 80, h: 30, installed: true, instVer: "v0.1.1"}
	m.cur = m.menuCur()
	v := m.viewMenu()
	if m.cur != 1 || !strings.Contains(v, "(v0.1.1)") || !strings.Contains(v, "Вышла новая версия v0.1.2") {
		t.Fatalf("cur %d\n%s", m.cur, v)
	}
	m.instVer = "v0.1.2"
	if v := m.viewMenu(); strings.Contains(v, "Вышла") || !strings.Contains(v, "последняя версия") {
		t.Fatal(v)
	}
	if (Model{}).menuCur() != 0 {
		t.Fatal("fresh computer must start on Install")
	}
	t.Log("\n" + v)
}

func TestUpdateWithoutRestart(t *testing.T) {
	m := Model{lang: "ru", scr: scResult, mode: "update", w: 80, h: 30, steps: app.InstallSteps(true)}
	m.steps[6].State, m.steps[6].Note, m.steps[6].NoteEN = app.Done, "ничего не изменилось, бота не трогал", "nothing changed, the bot was left alone"
	v := m.viewResult()
	if !strings.Contains(v, "Всё уже свежее") || !strings.Contains(v, "бота не трогал") {
		t.Fatal(v)
	}
	m.lang = "en"
	if v := m.viewResult(); !strings.Contains(v, "left alone") {
		t.Fatal(v)
	}
	m.lang, m.restarted = "ru", true
	if v := m.viewResult(); !strings.Contains(v, "бот перезапущен") {
		t.Fatal(v)
	}
	if menuItems[1].id != "update" || menuItems[2].id != "restart" {
		t.Fatal("menu order")
	}
}

func TestKeepScreen(t *testing.T) {
	start := func() Model {
		m := New(Options{Lang: "ru", NoAnim: true})
		m.scr = scAccess
		return press(m, "1")
	}
	for key, want := range map[string]int{"enter": 1, "2": 12, "3": 24, "4": 168, "6": 0} {
		if m := press(start(), key); m.scr != scConfirm || m.keep != want {
			t.Errorf("%s: screen %d keep %d", key, m.scr, m.keep)
		}
	}
	m := press(start(), "5")
	m.input = []rune("99 дней")
	if m = press(m, "enter"); m.scr != scKeepOwn || m.inputErr == "" {
		t.Error("99 days must be refused")
	}
	m = press(start(), "5")
	m.input = []rune("3 дня")
	if m = press(m, "enter"); m.scr != scConfirm || m.keep != 72 {
		t.Errorf("own: screen %d keep %d", m.scr, m.keep)
	}
	for _, v := range []string{start().viewKeep(), m.viewKeepOwn()} {
		if strings.Contains(v, "\u2014") {
			t.Error("a long dash on screen")
		}
	}
	t.Log("\n" + start().viewKeep())
}

func TestAppKeyScreen(t *testing.T) {
	m := New(Options{Lang: "ru", NoAnim: true})
	m.mode = "bigfiles"
	next, _ := m.afterChecks()
	m = next.(Model)
	m = press(m, "a", "enter")
	if m.scr != scKey || m.inputErr == "" || m.keyID != "" {
		t.Fatalf("letters taken as api_id: %+v", m.inputErr)
	}
	m = press(m, "backspace", "1", "2", "3", "enter")
	if m.keyID != "123" || m.inputErr != "" {
		t.Fatalf("api_id %q, %q", m.keyID, m.inputErr)
	}
	m = press(m, "f", "0", "enter")
	if m.checking || m.inputErr == "" {
		t.Fatal("a short api_hash went to Telegram")
	}
	if v := m.viewKey(); strings.Contains(v, "f0") || !strings.Contains(v, "••") {
		t.Fatal("api_hash is not hidden")
	}
	m = press(m, "esc")
	if m.scr != scKey || string(m.input) != "123" {
		t.Fatal("Esc must go back to api_id")
	}
	if m = press(m, "esc"); m.scr != scMenu {
		t.Fatal("Esc must leave")
	}
}
