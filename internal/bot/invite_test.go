package bot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
)

func TestInviteFlow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		line := filepath.Base(r.URL.Path) + " " + string(body)
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			line = strings.ToValidUTF8(line, "")
		} else {
			var v any
			json.Unmarshal(body, &v)
			var sb strings.Builder
			e := json.NewEncoder(&sb)
			e.SetEscapeHTML(false)
			e.Encode(v)
			line = filepath.Base(r.URL.Path) + " " + sb.String()
		}
		mu.Lock()
		calls = append(calls, line)
		mu.Unlock()
		io.WriteString(w, `{"ok":true,"result":{"message_id":5,"username":"test_bot"}}`)
	}))
	defer srv.Close()
	b := &Bot{cfg: &Config{Work: dir}, tg: NewTG(srv.URL, "T"), layout: config.Layout{Etc: dir, State: dir},
		pending: map[string]pending{}, edits: map[int64]*edit{}, wait: map[int64]string{},
		settings: &config.Settings{Owner: 1, Lang: "ru", Access: config.AccessOwner}}
	ctx := context.Background()
	took := func(f func()) string {
		mu.Lock()
		calls = nil
		mu.Unlock()
		f()
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(calls, "\n")
	}
	say := func(id int64, text string) string {
		return took(func() {
			b.handle(ctx, Update{Message: &Message{MessageID: 3, From: &User{ID: id, LanguageCode: "ru", FirstName: "Anna<b>"}, Chat: Chat{ID: id}, Text: text}})
		})
	}
	tap := func(id int64, data string) string {
		return took(func() {
			b.handle(ctx, Update{CallbackQuery: &CallbackQuery{ID: "1", From: User{ID: id}, Data: data, Message: &Message{MessageID: 4, Chat: Chat{ID: id}}}})
		})
	}
	codeRe := regexp.MustCompile(`https://t\.me/test_bot\?start=([A-Z2-7]{26})`)
	hours, people := "24", "1"
	live := func() []config.Invite { s := b.snapshot(); return s.LiveInvites(time.Now()) }
	late := func(id int64, code string) bool {
		return strings.Contains(say(id, "/start "+code), "уже не действует")
	}
	invite := func(days string) string {
		t.Helper()
		if got := tap(1, "set:invite"); !strings.Contains(got, "set:invite:p1") || !strings.Contains(got, "set:invite:many") || b.waiting(1) != "" {
			t.Fatalf("one or several must be the first question: %s", got)
		}
		if got := tap(1, "set:invite:many"); !strings.Contains(got, "set:invite:p3") || strings.Contains(got, "set:invite:p1\"") {
			t.Fatalf("how many: %s", got)
		}
		tap(1, "set:invite:p"+people)
		if got := say(1, "Аня"); !strings.Contains(got, "set:invite:7") {
			t.Fatalf("no choice of time: %s", got)
		}
		if got := tap(1, "set:invite:"+days); !strings.Contains(got, "✅ сутки") {
			t.Fatalf("no choice for the link: %s", got)
		}
		got := tap(1, "set:invite:"+days+":"+hours+":go")
		m := codeRe.FindStringSubmatch(got)
		if m == nil || !strings.Contains(got, "sendPhoto") {
			t.Fatalf("no card with a link: %.600s", got)
		}
		return m[1]
	}
	file := func() string {
		d, err := os.ReadFile(b.layout.SettingsFile())
		if err != nil {
			t.Fatal(err)
		}
		return string(d)
	}

	code := invite("7")
	if strings.Contains(file(), code) {
		t.Error("the code itself must not be on the disk")
	}
	if b.snapshot().Access != config.AccessList {
		t.Error("an invite turns the list on")
	}
	// чужие: тишина на всё
	for _, s := range []string{"/start", "/start " + strings.Repeat("A", 26), "/start " + code[:25], "/settings", "/start " + strings.ToLower(code), "привет"} {
		if got := say(66, s); got != "" {
			t.Errorf("a stranger got an answer to %q: %s", s, got)
		}
	}
	if got := took(func() {
		b.handle(ctx, Update{Message: &Message{From: &User{ID: 66}, Chat: Chat{ID: -100}, Text: "/start " + code}})
	}); got != "" || b.can(66) {
		t.Error("a code in a group must not work")
	}
	if got := say(1, "/start "+code); !strings.Contains(got, "Ссылка рабочая") || len(b.snapshot().Invites) != 1 {
		t.Error("the owner must not burn the link")
	}
	// десять человек сразу: войти должен один
	var wg sync.WaitGroup
	for id := int64(100); id < 110; id++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.handle(ctx, Update{Message: &Message{From: &User{ID: id, FirstName: "X<b>"}, Chat: Chat{ID: id}, Text: "/start " + code}})
		}()
	}
	wg.Wait()
	s := b.snapshot()
	if len(s.People) != 1 || len(live()) != 0 || s.People[0].Note != "Аня" {
		t.Fatalf("one link, one person: %+v %+v", s.People, s.Invites)
	}
	if d := time.Until(time.Unix(s.People[0].Until, 0)); d < 167*time.Hour || d > 168*time.Hour {
		t.Errorf("a week, got %v", d)
	}
	anna := s.People[0].ID
	mu.Lock()
	all := strings.Join(calls, "\n")
	mu.Unlock()
	if !strings.Contains(all, "По приглашению") || !strings.Contains(all, "X&lt;b&gt;") {
		t.Errorf("the owner must know, the name must be escaped: %.900s", all)
	}
	// гость не хозяин, даже с поддельной кнопкой
	tap(anna, "set:invite:0")
	tap(anna, "set:term:"+itoa(anna)+":0")
	if got := say(anna, "/settings"); got != "" || b.snapshot().People[0].Until == 0 || len(live()) != 0 {
		t.Error("a guest changed the settings")
	}
	// подпись не продлевает доступ, срок вышел - доступа нет, продлили - есть
	b.change(func(s *config.Settings) { s.People[0].Until = time.Now().Add(-time.Minute).Unix() })
	tap(1, "set:note:"+itoa(anna))
	say(1, "Аня с работы")
	if b.can(anna) || b.snapshot().People[0].Note != "Аня с работы" {
		t.Error("a new note must not bring the access back")
	}
	if got := say(anna, "/help"); !strings.Contains(got, "Срок доступа закончился") || strings.Contains(got, "yt-dlp") {
		t.Errorf("expired: %s", got)
	}
	tap(1, "set:term:"+itoa(anna)+":30")
	if !b.can(anna) {
		t.Error("extended")
	}
	tap(1, "set:del:"+itoa(anna))
	if b.can(anna) || !late(anna, code) || b.can(anna) {
		t.Error("removed person came back with the old link")
	}
	// отозванная и просроченная ссылки
	code = invite("0")
	tap(1, "set:unlink:"+live()[0].ID())
	if !late(70, code) || b.can(70) {
		t.Error("revoked link works")
	}
	code = invite("0")
	b.change(func(s *config.Settings) { s.Invites[len(s.Invites)-1].Until = time.Now().Unix() - 1 })
	if !late(70, code) || b.can(70) {
		t.Error("old link works")
	}
	code = invite("0")
	tap(1, "set:mode:owner")
	if say(70, "/start "+code) != "" {
		t.Error("only me means only me")
	}
	tap(1, "set:mode:list")
	if got := say(70, "/start "+code); !strings.Contains(got, "Доступ есть") || !b.can(70) {
		t.Errorf("must come in: %s", got)
	}
	code = invite("1")
	if say(70, "/start "+code); b.snapshot().People[0].Until != 0 || len(live()) != 1 {
		t.Error("someone with full access must not burn or shorten anything")
	}
	if got := tap(1, "set:people"); !strings.Contains(got, "Ссылки ждут: 1") {
		t.Errorf("%s", got)
	}
	if got := tap(1, "set:links"); !strings.Contains(got, "set:unlink:") || strings.Contains(got, code) {
		t.Errorf("%s", got)
	}
	// после перезапуска всё на месте
	l, err := config.LoadSettings(b.layout.SettingsFile())
	if err != nil || len(l.LiveInvites(time.Now())) != 1 || !l.Can(70) {
		t.Errorf("reload: %v %+v", err, l)
	}
	// ссылка на троих: один человек занимает одно место, четвёртый опоздал
	hours, people = "168", "3"
	code = invite("7")
	for _, id := range []int64{80, 80, 81} {
		say(id, "/start "+code)
	}
	if got := tap(1, "set:links"); !strings.Contains(got, "вошли 2 из 3") {
		t.Errorf("places: %s", got)
	}
	if got := say(82, "/start "+code); !strings.Contains(got, "Доступ есть") {
		t.Errorf("the third must come in: %s", got)
	}
	if !late(83, code) || b.can(83) {
		t.Error("the fourth must be told the link is over")
	}
	if p, _ := l.Find(70); p.Note != "Аня" {
		t.Errorf("one person keeps the name of the link: %q", p.Note)
	}
	s = b.snapshot()
	if p, _ := s.Find(82); p.Note != "Аня: Anna<b>" {
		t.Errorf("many people need their own names: %q", p.Note)
	}
	// хозяин передумал и кинул видео
	tap(1, "set:invite:p1")
	took(func() {
		if b.settingsInput(ctx, &Message{Chat: Chat{ID: 1}, Text: "https://youtu.be/x"}) || b.waiting(1) != "" {
			t.Error("a link must not become a name")
		}
	})
}

func TestInviteLimit(t *testing.T) {
	s := &config.Settings{Owner: 1, Access: config.AccessList}
	now := time.Now()
	for range config.InviteMax {
		if _, _, ok := s.NewInvite("x", 1, 24, 1, now); !ok {
			t.Fatal("too early")
		}
	}
	if _, _, ok := s.NewInvite("x", 1, 24, 1, now); ok {
		t.Fatal("no limit")
	}
	if _, _, ok := s.NewInvite("x", 1, 24, 1, now.Add(25*time.Hour)); !ok || len(s.LiveInvites(now.Add(25*time.Hour))) != 1 {
		t.Fatal("old links must go")
	}
	if s.NewInvite("x", 1, 24, 1, now.Add(100*24*time.Hour)); len(s.Invites) != 1 {
		t.Fatal("very old links must be forgotten")
	}
}

func TestPeopleListLong(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Text   string    `json:"text"`
			Markup *Keyboard `json:"reply_markup"`
		}
		json.NewDecoder(r.Body).Decode(&v)
		if v.Text != "" {
			last = v.Text
			for _, row := range v.Markup.Rows {
				last += "\n"
				for _, x := range row {
					last += "[" + x.Text + "|" + x.Data + "]"
					if len(x.Data) > 64 {
						t.Errorf("button data is too long: %s", x.Data)
					}
				}
			}
			if n := len([]rune(v.Text)); n > 4096 {
				t.Errorf("message of %d characters", n)
			}
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":5}}`)
	}))
	defer srv.Close()
	s := &config.Settings{Owner: 1, Lang: "ru", Access: config.AccessList}
	for i := int64(1); i <= 60; i++ {
		s.AddPerson(9000000000+i, strings.Repeat("Ж", 55)+itoa(i))
	}
	s.People[6].Note, s.People[20].Note, s.People[41].Note = "Алёна", "Аня Петрова", "аня 33"
	b := &Bot{cfg: &Config{Work: dir}, tg: NewTG(srv.URL, "T"), layout: config.Layout{Etc: dir, State: dir},
		edits: map[int64]*edit{}, wait: map[int64]string{}, settings: s}
	ctx := context.Background()
	tap := func(data string) string {
		last = ""
		b.handle(ctx, Update{CallbackQuery: &CallbackQuery{ID: "1", From: User{ID: 1}, Data: data, Message: &Message{MessageID: 4, Chat: Chat{ID: 1}}}})
		return last
	}
	find := func(q string) string {
		tap("set:find")
		last = ""
		b.handle(ctx, Update{Message: &Message{MessageID: 3, From: &User{ID: 1}, Chat: Chat{ID: 1}, Text: q}})
		return last
	}
	if got := tap("set:people"); !strings.Contains(got, "[1 / 6|") || !strings.Contains(got, "[10|set:edit:9000000010]") || strings.Contains(got, "[11|") {
		t.Errorf("page 1: %s", got)
	}
	if got := tap("set:people:5"); !strings.Contains(got, "[60|") || !strings.Contains(got, "[▶️|set:people:0]") {
		t.Errorf("the last page: %s", got)
	}
	tap("set:people:999")
	for q, want := range map[string]string{"7": "<b>7. Алёна", "№7": "<b>7. Алёна", "алена": "<b>7. Алёна", "9000000021": "<b>21. Аня Петрова", "петр": "<b>21. Аня Петрова", "33": "<b>33. Ж"} {
		if got := find(q); !strings.HasPrefix(got, want) || !strings.Contains(got, "set:del:") {
			t.Errorf("%q: %s", q, got)
		}
	}
	if got := find("аня"); !strings.Contains(got, "Нашёл: 2") || !strings.Contains(got, "[21|") || !strings.Contains(got, "[42|") {
		t.Errorf("two people: %s", got)
	}
	find("ж") // длинный ответ обязан влезть в сообщение
	if got := find("Зинаида"); !strings.Contains(got, "Никого не нашёл") || b.waiting(1) != "find" {
		t.Errorf("nobody: %s", got)
	}
	// убрали седьмого: остальные номера на месте, седьмой больше никому не достаётся
	if got := tap("set:del:9000000007"); !strings.Contains(got, "Доступа больше нет: 7. Алёна") || b.can(9000000007) {
		t.Errorf("remove: %s", got)
	}
	if got := find("8"); !strings.HasPrefix(got, "<b>8. ") {
		t.Errorf("numbers moved: %s", got)
	}
	tap("set:del:9000000060")
	b.change(func(s *config.Settings) { s.AddPerson(5, "Новый") })
	l, err := config.LoadSettings(b.layout.SettingsFile())
	if p, _ := l.Find(5); err != nil || p.No != 61 {
		t.Errorf("a number was given twice: %d %v", p.No, err)
	}
}
