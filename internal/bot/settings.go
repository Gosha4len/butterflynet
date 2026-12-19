package bot

// /settings: the owner changes the bot from Telegram itself, with buttons.
// Name, description and photo go to Telegram (setMyName, setMyShortDescription, setMyDescription,
// setMyProfilePhoto). Language, people and quality are kept in settings.json.
// The @username can only be changed in @BotFather: Telegram gives bots no method for it.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/OWNER/ghmnet/internal/config"
)

const shareRequestID = 7

func (b *Bot) snapshot() config.Settings {
	b.smu.Lock()
	defer b.smu.Unlock()
	s := *b.settings
	s.Allowed = append([]int64(nil), b.settings.Allowed...)
	return s
}

// change edits the settings under the lock and saves them.
func (b *Bot) change(f func(s *config.Settings)) error {
	b.smu.Lock()
	defer b.smu.Unlock()
	next := *b.settings
	next.Allowed = append([]int64(nil), b.settings.Allowed...)
	f(&next)
	if err := config.SaveSettings(b.layout.SettingsFile(), &next); err != nil {
		return err
	}
	*b.settings = next
	return nil
}

func (b *Bot) setWait(chat int64, what string) {
	b.smu.Lock()
	defer b.smu.Unlock()
	if what == "" {
		delete(b.wait, chat)
	} else {
		b.wait[chat] = what
	}
}

func (b *Bot) waiting(chat int64) string {
	b.smu.Lock()
	defer b.smu.Unlock()
	return b.wait[chat]
}

func btn(text, data string) Button { return Button{Text: text, Data: data} }

func (b *Bot) settingsMenu() (string, *Keyboard) {
	s := b.snapshot()
	var me struct {
		FirstName string `json:"first_name"`
		Username  string `json:"username"`
	}
	b.tg.Call(context.Background(), "getMe", nil, &me)
	lang := "Русский"
	if s.Lang == "en" {
		lang = "English"
	}
	text := fmt.Sprintf(T(
		"<b>⚙️ Настройки</b>\n\nИмя: <b>%s</b>\nАдрес: @%s\nЯзык: %s\nКачество до: %dp\nДоступ: ты и ещё %d чел.",
		"<b>⚙️ Settings</b>\n\nName: <b>%s</b>\nAddress: @%s\nLanguage: %s\nQuality up to: %dp\nAccess: you and %d more"),
		escape(me.FirstName), escape(me.Username), lang, s.MaxP, len(s.Allowed))
	kb := &Keyboard{Rows: [][]Button{
		{btn(T("✏️ Имя", "✏️ Name"), "set:name"), btn(T("🖼 Аватарка", "🖼 Photo"), "set:photo")},
		{btn(T("📝 Описание", "📝 Description"), "set:desc"), btn(T("🌐 Язык", "🌐 Language"), "set:lang")},
		{btn(T("👥 Доступ", "👥 Access"), "set:people"), btn(T("🎞 Качество", "🎞 Quality"), "set:q")},
		{btn(T("🔗 Сменить @адрес", "🔗 Change @address"), "set:user")},
		{btn(T("✖️ Закрыть", "✖️ Close"), "set:close")},
	}}
	return text, kb
}

// showSettings sends the menu, or redraws it in place when msg != 0.
func (b *Bot) showSettings(ctx context.Context, chat, msg int64) {
	text, kb := b.settingsMenu()
	if msg != 0 {
		b.tg.Edit(ctx, chat, msg, text, kb)
		return
	}
	b.tg.Send(ctx, chat, text, 0, kb)
}

func backRow() []Button { return []Button{btn(T("⬅️ Назад", "⬅️ Back"), "set:menu")} }

func (b *Bot) settingsButton(ctx context.Context, cq *CallbackQuery, args []string) {
	chat, msg := cq.Message.Chat.ID, cq.Message.MessageID
	b.tg.Answer(ctx, cq.ID, "", false)
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	switch arg(0) {
	case "menu":
		b.setWait(chat, "")
		b.showSettings(ctx, chat, msg)
	case "close":
		b.setWait(chat, "")
		b.tg.Delete(ctx, chat, msg)
	case "name":
		b.setWait(chat, "name")
		b.tg.Edit(ctx, chat, msg, T("Пришли новое имя бота (до 64 знаков). Его видно в списке чатов.",
			"Send the new bot name (up to 64 characters). It shows in the chat list."), &Keyboard{Rows: [][]Button{backRow()}})
	case "desc":
		b.setWait(chat, "desc")
		b.tg.Edit(ctx, chat, msg, T("Пришли описание (до 120 знаков). Его видно в профиле бота и в пустом чате с ним.\nЧтобы убрать, пришли «-».",
			"Send a description (up to 120 characters). It shows in the bot profile and in an empty chat.\nSend \"-\" to remove it."),
			&Keyboard{Rows: [][]Button{backRow()}})
	case "photo":
		b.setWait(chat, "photo")
		b.tg.Edit(ctx, chat, msg, T("Пришли картинку для аватарки (как фото, не файлом).",
			"Send a picture for the avatar (as a photo, not as a file)."),
			&Keyboard{Rows: [][]Button{{btn(T("🗑 Убрать аватарку", "🗑 Remove the avatar"), "set:nophoto")}, backRow()}})
	case "nophoto":
		b.setWait(chat, "")
		if err := b.tg.Call(ctx, "removeMyProfilePhoto", map[string]any{}, nil); err != nil {
			log.Printf("removeMyProfilePhoto: %v", err)
		}
		b.showSettings(ctx, chat, msg)
	case "lang":
		if arg(1) == "" {
			b.tg.Edit(ctx, chat, msg, "🌐", &Keyboard{Rows: [][]Button{
				{btn("Русский", "set:lang:ru"), btn("English", "set:lang:en")}, backRow()}})
			return
		}
		l := arg(1)
		if l != "en" {
			l = "ru"
		}
		if err := b.change(func(s *config.Settings) { s.Lang = l }); err != nil {
			log.Printf("settings: %v", err)
		}
		SetLang(l)
		b.setCommands(ctx)
		b.showSettings(ctx, chat, msg)
	case "q":
		if arg(1) == "" {
			var row []Button
			for _, p := range []int{480, 720, 1080, 1440, 2160} {
				row = append(row, btn(strconv.Itoa(p)+"p", "set:q:"+strconv.Itoa(p)))
			}
			b.tg.Edit(ctx, chat, msg, T("Самое высокое качество видео, которое показывать в кнопках.\nВыше 1080 файлы часто не влезают в лимит Telegram (50 МБ).",
				"The highest video quality to offer in the buttons.\nAbove 1080 files often do not fit the Telegram limit (50 MB)."),
				&Keyboard{Rows: [][]Button{row, backRow()}})
			return
		}
		p, err := strconv.Atoi(arg(1))
		if err == nil && p >= 144 && p <= 4320 {
			b.change(func(s *config.Settings) { s.MaxP = p })
			b.cfg.MaxP = p
		}
		b.showSettings(ctx, chat, msg)
	case "people":
		b.showPeople(ctx, chat, msg)
	case "add":
		b.setWait(chat, "add")
		kb := map[string]any{
			"keyboard": [][]map[string]any{{{
				"text":          T("👤 Выбрать человека", "👤 Pick a person"),
				"request_users": map[string]any{"request_id": shareRequestID, "user_is_bot": false, "max_quantity": 1, "request_name": true, "request_username": true},
			}}},
			"resize_keyboard": true, "one_time_keyboard": true,
		}
		b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "reply_markup": kb,
			"text": T("Нажми кнопку внизу и выбери человека из своих контактов. Или пришли его числовой Telegram ID.",
				"Tap the button below and pick a person from your contacts. Or send their numeric Telegram ID.")}, nil)
	case "del":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		b.change(func(s *config.Settings) {
			out := s.Allowed[:0]
			for _, a := range s.Allowed {
				if a != id {
					out = append(out, a)
				}
			}
			s.Allowed = out
		})
		b.showPeople(ctx, chat, msg)
	case "user":
		var me struct {
			Username string `json:"username"`
		}
		b.tg.Call(ctx, "getMe", nil, &me)
		b.tg.Edit(ctx, chat, msg, fmt.Sprintf(T(
			"@адрес Telegram даёт менять только в @BotFather:\n1. Открой @BotFather и нажми <b>Open</b> (или напиши /mybots).\n2. Выбери @%s.\n3. Bot Settings → Edit Username (по-русски может быть «Изменить имя пользователя»).\n4. Новый адрес должен кончаться на <code>bot</code>.",
			"Telegram lets you change the @address only in @BotFather:\n1. Open @BotFather and tap <b>Open</b> (or send /mybots).\n2. Pick @%s.\n3. Bot Settings → Edit Username.\n4. The new address must end in <code>bot</code>."), escape(me.Username)),
			&Keyboard{Rows: [][]Button{backRow()}})
	}
}

func (b *Bot) showPeople(ctx context.Context, chat, msg int64) {
	s := b.snapshot()
	text := T("<b>👥 Доступ</b>\n\nБот отвечает тебе и людям из этого списка. Остальных молча не замечает.",
		"<b>👥 Access</b>\n\nThe bot answers you and the people in this list. It silently ignores everyone else.")
	kb := &Keyboard{}
	for _, id := range s.Allowed {
		name := strconv.FormatInt(id, 10)
		var c struct {
			FirstName string `json:"first_name"`
			Username  string `json:"username"`
		}
		if b.tg.Call(ctx, "getChat", map[string]any{"chat_id": id}, &c) == nil && c.FirstName != "" {
			name = c.FirstName
			if c.Username != "" {
				name += " @" + c.Username
			}
		}
		kb.Rows = append(kb.Rows, []Button{btn("🗑 "+name, "set:del:"+strconv.FormatInt(id, 10))})
	}
	kb.Rows = append(kb.Rows, []Button{btn(T("➕ Добавить человека", "➕ Add a person"), "set:add")}, backRow())
	b.tg.Edit(ctx, chat, msg, text, kb)
}

func removeKeyboard() map[string]any { return map[string]any{"remove_keyboard": true} }

func (b *Bot) addPerson(ctx context.Context, chat, id int64, name string) {
	b.setWait(chat, "")
	if id == b.snapshot().Owner {
		b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": T("Это ты 🙂", "That is you 🙂"), "reply_markup": removeKeyboard()}, nil)
		return
	}
	b.change(func(s *config.Settings) {
		for _, a := range s.Allowed {
			if a == id {
				return
			}
		}
		s.Allowed = append(s.Allowed, id)
	})
	if name == "" {
		name = strconv.FormatInt(id, 10)
	}
	b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "reply_markup": removeKeyboard(),
		"text": fmt.Sprintf(T("✅ %s теперь может пользоваться ботом. Пусть найдёт его и нажмёт «Старт».",
			"✅ %s can use the bot now. Ask them to open it and tap Start."), name)}, nil)
}

// settingsInput handles what the owner sends after a settings button. true = the message was used.
func (b *Bot) settingsInput(ctx context.Context, m *Message) bool {
	chat := m.Chat.ID
	if m.UsersShared != nil && m.UsersShared.RequestID == shareRequestID && len(m.UsersShared.Users) > 0 {
		u := m.UsersShared.Users[0]
		name := u.FirstName
		if u.Username != "" {
			name += " @" + u.Username
		}
		b.addPerson(ctx, chat, u.UserID, name)
		return true
	}
	what := b.waiting(chat)
	if what == "" {
		return false
	}
	text := strings.TrimSpace(m.Text)
	if strings.HasPrefix(text, "/") { // a command cancels the wait
		b.setWait(chat, "")
		b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": "👌", "reply_markup": removeKeyboard()}, nil)
		return strings.HasPrefix(text, "/cancel")
	}
	done := func(err error) {
		b.setWait(chat, "")
		if err != nil {
			log.Printf("settings %s: %v", what, err)
			b.tg.Send(ctx, chat, T("❌ Telegram не принял: ", "❌ Telegram refused it: ")+escape(shortErr(err)), m.MessageID, nil)
			return
		}
		b.tg.Send(ctx, chat, T("✅ Готово", "✅ Done"), m.MessageID, nil)
		b.showSettings(ctx, chat, 0)
	}
	switch what {
	case "name":
		if text == "" || utf8.RuneCountInString(text) > 64 {
			b.tg.Send(ctx, chat, T("Нужно от 1 до 64 знаков, пришли ещё раз.", "It must be 1 to 64 characters, send again."), m.MessageID, nil)
			return true
		}
		done(b.tg.Call(ctx, "setMyName", map[string]any{"name": text}, nil))
	case "desc":
		if text == "-" {
			text = ""
		}
		if utf8.RuneCountInString(text) > 120 {
			b.tg.Send(ctx, chat, T("Длиннее 120 знаков, сократи.", "Longer than 120 characters, make it shorter."), m.MessageID, nil)
			return true
		}
		err := b.tg.Call(ctx, "setMyShortDescription", map[string]any{"short_description": text}, nil)
		if err == nil {
			err = b.tg.Call(ctx, "setMyDescription", map[string]any{"description": text}, nil)
		}
		done(err)
	case "photo":
		if len(m.Photo) == 0 {
			b.tg.Send(ctx, chat, T("Нужна картинка, отправленная как фото.", "I need a picture sent as a photo."), m.MessageID, nil)
			return true
		}
		done(b.setPhoto(ctx, m.Photo[len(m.Photo)-1].FileID))
	case "add":
		id, err := strconv.ParseInt(text, 10, 64)
		if err != nil || id <= 0 {
			b.tg.Send(ctx, chat, T("Нажми кнопку «Выбрать человека» внизу или пришли числовой ID.", "Tap \"Pick a person\" below or send a numeric ID."), m.MessageID, nil)
			return true
		}
		b.addPerson(ctx, chat, id, "")
	default:
		b.setWait(chat, "")
		return false
	}
	return true
}

func (b *Bot) setPhoto(ctx context.Context, fileID string) error {
	data, err := b.tg.GetFile(ctx, fileID, 10<<20)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(b.cfg.Work, "photo")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "avatar.jpg")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return err
	}
	photo, _ := json.Marshal(map[string]string{"type": "static", "photo": "attach://avatar"})
	return b.tg.Upload(ctx, "setMyProfilePhoto", map[string]string{"photo": string(photo)},
		[]FilePart{{Field: "avatar", Path: p}}, nil)
}

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && i+2 < len(s) {
		s = s[i+2:]
	}
	return truncRunes(s, 200)
}

// setCommands fills the "/" menu in the chat in the current language.
func (b *Bot) setCommands(ctx context.Context) {
	common := []map[string]string{
		{"command": "start", "description": T("Как пользоваться", "How to use")},
	}
	b.tg.Call(ctx, "setMyCommands", map[string]any{"commands": common}, nil)
	owner := append(common, map[string]string{"command": "settings", "description": T("Настройки бота", "Bot settings")})
	b.tg.Call(ctx, "setMyCommands", map[string]any{"commands": owner,
		"scope": map[string]any{"type": "chat", "chat_id": b.snapshot().Owner}}, nil)
}
