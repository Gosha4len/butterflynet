package bot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// chatSim: чат хозяина, как его видит Telegram. Помнит, висит ли кнопка выбора контакта.
type chatSim struct {
	mu      sync.Mutex
	next    int64
	pick    bool
	calls   int             // ответы, которые человек увидит
	answers int             // ответы на нажатие
	buttons map[string]bool // все кнопки, которые бот показал
	texts   []string
}

func (c *chatSim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Text   string `json:"text"`
		Markup struct {
			Keyboard []any      `json:"keyboard"`
			Remove   bool       `json:"remove_keyboard"`
			Inline   [][]Button `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	body, _ := io.ReadAll(r.Body)
	json.Unmarshal(body, &v)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch filepath.Base(r.URL.Path) {
	case "answerCallbackQuery":
		c.answers++
	case "sendMessage", "editMessageText", "deleteMessage", "sendPhoto":
		c.calls++
		c.texts = append(c.texts, v.Text)
	}
	if len(v.Markup.Keyboard) > 0 {
		c.pick = true
	}
	if v.Markup.Remove {
		c.pick = false
	}
	for _, row := range v.Markup.Inline {
		for _, x := range row {
			c.buttons[x.Data] = true
		}
	}
	c.next++
	io.WriteString(w, `{"ok":true,"result":{"message_id":`+itoa(c.next)+`,"username":"test_bot"}}`)
}

func newSim(t *testing.T) (*chatSim, *Bot, func(string), func(Message)) {
	c := &chatSim{next: 100, buttons: map[string]bool{}}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	b := &Bot{cfg: &Config{Work: dir}, tg: NewTG(srv.URL, "T"), layout: config.Layout{Etc: dir, State: dir},
		pending: map[string]pending{}, edits: map[int64]*edit{}, wait: map[int64]string{},
		settings: &config.Settings{Owner: 1, Lang: "ru", Access: config.AccessList, MaxP: 1080, People: []config.Person{{ID: 5, Note: "Аня", No: 1}}}}
	ctx := context.Background()
	tap := func(data string) {
		b.handle(ctx, Update{CallbackQuery: &CallbackQuery{ID: "1", From: User{ID: 1}, Data: data, Message: &Message{MessageID: 4, Chat: Chat{ID: 1}}}})
	}
	say := func(m Message) {
		m.MessageID, m.From, m.Chat = 3, &User{ID: 1, LanguageCode: "ru"}, Chat{ID: 1}
		b.handle(ctx, Update{Message: &m})
	}
	return c, b, tap, say
}

// Кнопка выбора контакта должна уходить, что бы хозяин ни сделал дальше.
func TestContactButtonGoes(t *testing.T) {
	t.Parallel()
	ways := map[string]func(tap func(string), say func(Message)){
		"menu":     func(tap func(string), say func(Message)) { tap("set:menu") },
		"people":   func(tap func(string), say func(Message)) { tap("set:people") },
		"invite":   func(tap func(string), say func(Message)) { tap("set:invite") },
		"close":    func(tap func(string), say func(Message)) { tap("set:close") },
		"settings": func(tap func(string), say func(Message)) { say(Message{Text: "/settings"}) },
		"start":    func(tap func(string), say func(Message)) { say(Message{Text: "/start"}) },
		"cancel":   func(tap func(string), say func(Message)) { say(Message{Text: "/cancel"}) },
		"button":   func(tap func(string), say func(Message)) { say(Message{Text: "✖️ Отмена"}) },
		"file": func(tap func(string), say func(Message)) {
			say(Message{Video: &TGFile{FileID: "f", FileSize: 9, Duration: 3}})
		},
		"by id":   func(tap func(string), say func(Message)) { say(Message{Text: "77 Мама"}) },
		"id only": func(tap func(string), say func(Message)) { say(Message{Text: "77"}) },
		"picked": func(tap func(string), say func(Message)) {
			m := Message{}
			json.Unmarshal([]byte(`{"users_shared":{"request_id":7,"users":[{"user_id":77,"first_name":"Мама"}]}}`), &m)
			say(m)
		},
	}
	for name, leave := range ways {
		c, b, tap, say := newSim(t)
		tap("set:add")
		if !c.pick || b.snapshot().Pick <= 0 {
			t.Fatalf("%s: the contact button did not open", name)
		}
		leave(tap, say)
		if c.pick || b.snapshot().Pick != -1 {
			t.Errorf("%s: the contact button is still there", name)
		}
		if b.waiting(1) == "add" {
			t.Errorf("%s: still waiting for a person", name)
		}
	}
	// неверный ID: кнопка нужна, остаётся
	c, b, tap, say := newSim(t)
	tap("set:add")
	if say(Message{Text: "мама"}); !c.pick {
		t.Error("a typo must not take the button away")
	}
	// бот перезапустился и забыл, чего ждал, но про кнопку помнит
	l, err := config.LoadSettings(b.layout.SettingsFile())
	if err != nil {
		t.Fatal(err)
	}
	b.settings, b.wait = l, map[int64]string{}
	if say(Message{Text: "/settings"}); c.pick {
		t.Error("after a restart the button stays")
	}
	// кнопка висит ещё от старой версии: убрать один раз, потом не писать
	c, b, _, say = newSim(t)
	c.pick = true
	say(Message{Text: "/settings"})
	n := c.calls
	if say(Message{Text: "/settings"}); c.pick || c.calls-n != 1 {
		t.Errorf("old button: still there %v, extra messages %d", c.pick, c.calls-n-1)
	}
}

// Передумал отвечать и кинул другое: ссылка не должна стать именем бота или подписью.
func TestOldQuestionForgotten(t *testing.T) {
	t.Parallel()
	for _, q := range []string{"set:name", "set:photo", "set:keep:own", "set:note:5", "set:find", "set:invite", "set:add"} {
		_, b, tap, _ := newSim(t)
		tap(q)
		if b.waiting(1) == "" {
			t.Fatalf("%s asks nothing", q)
		}
		m := &Message{From: &User{ID: 1}, Chat: Chat{ID: 1}, Text: "https://youtu.be/x"}
		b.leaveSettings(context.Background(), m)
		if b.settingsInput(context.Background(), m) || b.waiting(1) != "" {
			t.Errorf("%s: a link was taken for an answer", q)
		}
		tap(q)
		if tap("set:links"); b.waiting(1) != "" {
			t.Errorf("%s: another button did not cancel the question", q)
		}
	}
}

// Нажать каждую кнопку настроек, до которой можно дойти: бот отвечает на нажатие и что-то показывает.
func TestEverySettingsButton(t *testing.T) {
	t.Parallel()
	c, _, tap, say := newSim(t)
	say(Message{Text: "/settings"})
	done := map[string]bool{}
	for more := true; more; {
		more = false
		c.mu.Lock()
		var todo []string
		for d := range c.buttons {
			if !done[d] && strings.HasPrefix(d, "set:") {
				todo = append(todo, d)
			}
		}
		c.mu.Unlock()
		for _, d := range todo {
			done[d], more = true, true
			if strings.HasPrefix(d, "set:invite:") && !strings.HasPrefix(d, "set:invite:7") && !strings.HasPrefix(d, "set:invite:0:24:1") {
				continue // остальные сроки устроены так же
			}
			if strings.HasPrefix(d, "set:invite:") { // ждёт имя
				tap("set:invite")
				say(Message{Text: "Аня"})
			}
			calls, answers := c.calls, c.answers
			tap(d)
			if c.calls == calls || c.answers == answers {
				t.Errorf("%s: nothing happens", d)
			}
			if len(d) > 64 {
				t.Errorf("%s: too long for Telegram", d)
			}
			if c.pick && d != "set:add" {
				t.Errorf("%s: the contact button is still there", d)
			}
			if d == "set:invite" {
				say(Message{Text: "Аня"})
			}
		}
	}
	if len(done) < 40 {
		t.Errorf("only %d buttons found", len(done))
	}
	t.Logf("%d buttons", len(done))
}
