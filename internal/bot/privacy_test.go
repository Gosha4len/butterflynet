package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
)

func TestPrivacy(t *testing.T) {
	t.Parallel()
	b := &Bot{cfg: &Config{Work: filepath.Join(t.TempDir(), "jobs")}, settings: &config.Settings{Owner: 1}}
	ru, en := withLang(context.Background(), "ru"), withLang(context.Background(), "en")
	if s := b.privacyText(ru); !strings.Contains(s, "сразу после отправки") || !strings.Contains(s, "не Telegram") {
		t.Error(s)
	}
	b.settings.KeepHours = 24
	for _, s := range []string{b.privacyText(ru), b.privacyText(en)} {
		if !strings.Contains(s, "24") || strings.Contains(s, "%!") || strings.ContainsAny(s, "\u2013\u2014") || len([]rune(s)) > 4000 {
			t.Error(s)
		}
	}
	os.MkdirAll(b.keepDir(), 0o700)
	for _, c := range []int64{5, 55} {
		os.WriteFile(b.keepPath(c, 9), []byte("x"), 0o600)
	}
	b.dropKept(5)
	if fileExists(b.keepPath(5, 9)) || !fileExists(b.keepPath(55, 9)) {
		t.Error("only the files of this person must go")
	}
}

// Человек сам смотрит и стирает свои данные. Чужим и хозяину кнопка не даётся.
func TestForgetMe(t *testing.T) {
	t.Parallel()
	for _, access := range []string{config.AccessList, config.AccessAll} {
		c, b, _, _ := newSim(t)
		b.settings.Access = access
		b.settings.KeepHours = 24
		b.settings.Langs = map[int64]string{5: "ru"}
		b.settings.Invites = []config.Invite{{Hash: "h", By: []int64{5}}}
		b.settings.People[0].Until = 1 // срок вышел, но удалить своё всё равно можно
		os.MkdirAll(b.keepDir(), 0o700)
		os.WriteFile(b.keepPath(5, 9), []byte("x"), 0o600)
		stopped := false
		b.jobs = map[string]context.CancelFunc{"5:7": func() { stopped = true }, "55:7": func() { t.Error("someone else's download stopped") }}
		ctx := context.Background()
		say := func(id int64, text string) string {
			c.texts = nil
			b.handle(ctx, Update{Message: &Message{MessageID: 3, From: &User{ID: id, LanguageCode: "ru"}, Chat: Chat{ID: id}, Text: text}})
			return strings.Join(c.texts, "|")
		}
		tap := func(id int64, data string) string {
			c.texts = nil
			b.handle(ctx, Update{CallbackQuery: &CallbackQuery{ID: "1", From: User{ID: id, LanguageCode: "ru"}, Data: data, Message: &Message{MessageID: 4, Chat: Chat{ID: id}}}})
			return strings.Join(c.texts, "|")
		}
		if got := say(5, "/privacy"); !strings.Contains(got, "Аня") || !strings.Contains(got, "Больших файлов: 1") || !c.buttons["fg:ask"] {
			t.Fatalf("%s: %s", access, got)
		}
		if got := tap(5, "fg:ask"); !c.buttons["fg:yes"] || strings.Contains(got, "приглашение сгорит") != (access == config.AccessList) || !strings.Contains(got, "не узнает") {
			t.Fatalf("%s: %s", access, got)
		}
		if tap(5, "fg:no"); len(b.snapshot().People) != 1 {
			t.Fatal("deleted after No")
		}
		if got := tap(1, "fg:yes"); got != "" || b.snapshot().Owner != 1 {
			t.Errorf("the owner: %s", got)
		}
		if got := tap(5, "fg:yes"); !strings.Contains(got, "удалены") || strings.Contains(got, "|") {
			t.Errorf("%s: %s", access, got) // ровно одно сообщение: хозяину ничего
		}
		data, _ := os.ReadFile(b.layout.SettingsFile())
		if s := b.snapshot(); len(s.People) != 0 || len(s.Langs) != 0 || s.Invites[0].By[0] != 0 || strings.Contains(string(data), "Аня") || fileExists(b.keepPath(5, 9)) || !stopped {
			t.Errorf("%s: something is left: %+v %v", access, s, stopped)
		}
		if got := say(5, "/privacy"); (got == "") != (access == config.AccessList) {
			t.Errorf("%s after: %s", access, got) // при списке он теперь чужой, чужим бот молчит
		}
	}
}

// Весь путь: вошёл по ссылке, удалил данные, пришёл по той же ссылке - вежливый отказ.
func TestForgottenLinkAnswers(t *testing.T) {
	t.Parallel()
	c, b, _, _ := newSim(t)
	var code string
	b.change(func(s *config.Settings) { code, _, _ = s.NewInvite("Друзья", 0, 24, 3, time.Now()) })
	start := func() string {
		c.texts = nil
		b.handle(context.Background(), Update{Message: &Message{MessageID: 3, From: &User{ID: 9, FirstName: "Ира", LanguageCode: "ru"}, Chat: Chat{ID: 9}, Text: "/start " + code}})
		return strings.Join(c.texts, "|")
	}
	if got := start(); !strings.Contains(got, "Доступ есть") {
		t.Fatalf("%q", got)
	}
	b.handle(context.Background(), Update{CallbackQuery: &CallbackQuery{ID: "1", From: User{ID: 9}, Data: "fg:yes", Message: &Message{MessageID: 4, Chat: Chat{ID: 9}}}})
	if got := start(); !strings.Contains(got, "уже не действует") || b.can(9) {
		t.Fatalf("%q", got)
	}
}
