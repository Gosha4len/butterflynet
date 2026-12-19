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

	"github.com/Gosha4len/butterflynet/internal/config"
)

const shareRequestID = 7

func (b *Bot) snapshot() config.Settings {
	b.smu.Lock()
	defer b.smu.Unlock()
	s := *b.settings
	s.People = append([]config.Person(nil), b.settings.People...)
	return s
}

// change edits the settings under the lock and saves them.
func (b *Bot) change(f func(s *config.Settings)) error {
	b.smu.Lock()
	defer b.smu.Unlock()
	next := *b.settings
	next.People = append([]config.Person(nil), b.settings.People...)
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
		"<b>⚙️ Настройки</b>\n\nИмя: <b>%s</b>\nАдрес: @%s\nЯзык: %s\nКачество до: %dp\nКто пользуется: %s",
		"<b>⚙️ Settings</b>\n\nName: <b>%s</b>\nAddress: @%s\nLanguage: %s\nQuality up to: %dp\nWho may use it: %s"),
		escape(me.FirstName), escape(me.Username), lang, s.MaxP, accessLine(&s))
	kb := &Keyboard{Rows: [][]Button{
		{btn(T("✏️ Имя", "✏️ Name"), "set:name"), btn(T("🖼 Аватарка", "🖼 Photo"), "set:photo")},
		{btn(T("📝 Описание", "📝 Description"), "set:desc"), btn(T("🌐 Язык", "🌐 Language"), "set:lang")},
		{btn(T("👥 Кто пользуется", "👥 Who may use it"), "set:people"), btn(T("🎞 Качество", "🎞 Quality"), "set:q")},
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
	case "mode":
		mode := arg(1)
		if mode == config.AccessOwner || mode == config.AccessList || mode == config.AccessAll {
			b.change(func(s *config.Settings) { s.Access = mode })
		}
		b.showPeople(ctx, chat, msg)
	case "add":
		b.askPerson(ctx, chat)
	case "edit":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		if id > 0 {
			b.setWait(chat, "note:"+strconv.FormatInt(id, 10)+":")
			b.tg.Send(ctx, chat, fmt.Sprintf(T("Пришли новую подпись для %d (кто это, до 60 знаков).", "Send a new note for %d (who it is, up to 60 characters)."), id), 0, nil)
		}
	case "del":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		b.change(func(s *config.Settings) { s.RemovePerson(id) })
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

// accessLine is the short form for the main settings screen.
func accessLine(s *config.Settings) string {
	switch s.Access {
	case config.AccessAll:
		return T("все", "everyone")
	case config.AccessList:
		return fmt.Sprintf(T("ты и список (%d)", "you and the list (%d)"), len(s.People))
	}
	return T("только ты", "only you")
}

func modeButton(cur, mode, text string) Button {
	if cur == mode {
		text = "✅ " + text
	}
	return btn(text, "set:mode:"+mode)
}

func (b *Bot) showPeople(ctx context.Context, chat, msg int64) {
	s := b.snapshot()
	text := T("<b>👥 Кто пользуется ботом</b>\n\n", "<b>👥 Who may use the bot</b>\n\n")
	switch s.Access {
	case config.AccessOwner:
		text += T("Сейчас: <b>только ты</b>. Остальных бот молча не замечает.", "Now: <b>only you</b>. The bot silently ignores everyone else.")
	case config.AccessList:
		text += T("Сейчас: <b>ты и люди из списка</b>. Остальных бот молча не замечает.", "Now: <b>you and the people in the list</b>. The bot silently ignores everyone else.")
	case config.AccessAll:
		text += T("Сейчас: <b>все</b>. Любой, кто найдёт бота, качает через твой компьютер и интернет.",
			"Now: <b>everyone</b>. Anyone who finds the bot downloads through your computer and internet.")
	}
	text += T("\nНастройки всегда меняешь только ты.", "\nOnly you can change the settings.")
	if len(s.People) > 0 {
		text += T("\n\n<b>Список:</b>", "\n\n<b>The list:</b>")
		for _, p := range s.People {
			note := p.Note
			if note == "" {
				note = T("без подписи", "no note")
			}
			text += fmt.Sprintf("\n• %s · <code>%d</code>", escape(note), p.ID)
		}
		if s.Access != config.AccessList {
			text += T("\n<i>Список сейчас не действует: включи «Я и список».</i>", "\n<i>The list is not in use now: turn on \"Me and the list\".</i>")
		}
	}
	kb := &Keyboard{Rows: [][]Button{
		{modeButton(s.Access, config.AccessOwner, T("Только я", "Only me")), modeButton(s.Access, config.AccessList, T("Я и список", "Me and the list"))},
		{modeButton(s.Access, config.AccessAll, T("Все", "Everyone"))},
	}}
	for _, p := range s.People {
		label := p.Note
		if label == "" {
			label = strconv.FormatInt(p.ID, 10)
		}
		id := strconv.FormatInt(p.ID, 10)
		kb.Rows = append(kb.Rows, []Button{btn("✏️ "+truncRunes(label, 24), "set:edit:"+id), btn("🗑", "set:del:"+id)})
	}
	kb.Rows = append(kb.Rows, []Button{btn(T("➕ Добавить человека", "➕ Add a person"), "set:add")}, backRow())
	b.tg.Edit(ctx, chat, msg, text, kb)
}

func removeKeyboard() map[string]any { return map[string]any{"remove_keyboard": true} }

func (b *Bot) askPerson(ctx context.Context, chat int64) {
	b.setWait(chat, "add")
	kb := map[string]any{
		"keyboard": [][]map[string]any{{{
			"text":          T("👤 Выбрать из контактов", "👤 Pick from contacts"),
			"request_users": map[string]any{"request_id": shareRequestID, "user_is_bot": false, "max_quantity": 1, "request_name": true, "request_username": true},
		}}},
		"resize_keyboard": true, "one_time_keyboard": true,
	}
	b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "reply_markup": kb, "parse_mode": "HTML",
		"text": T("Нажми кнопку внизу и выбери человека из контактов.\nИли пришли его Telegram ID и подпись, например:\n<code>123456789 Мама</code>",
			"Tap the button below and pick a person from your contacts.\nOr send their Telegram ID and a note, like:\n<code>123456789 Mom</code>")}, nil)
}

// askNote: after picking a person, the owner writes who it is.
func (b *Bot) askNote(ctx context.Context, chat, id int64, suggested string) {
	b.setWait(chat, "note:"+strconv.FormatInt(id, 10)+":"+suggested)
	text := fmt.Sprintf(T("Как подписать <code>%d</code>? Пришли подпись (кто это, до 60 знаков).", "How to note <code>%d</code>? Send a note (who it is, up to 60 characters)."), id)
	if suggested != "" {
		text += fmt.Sprintf(T("\nИли «-», чтобы оставить «%s».", "\nOr \"-\" to keep \"%s\"."), escape(suggested))
	}
	b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML", "reply_markup": removeKeyboard()}, nil)
}

func (b *Bot) savePerson(ctx context.Context, chat, id int64, note string) {
	b.setWait(chat, "")
	ok := false
	b.change(func(s *config.Settings) {
		ok = s.AddPerson(id, note)
		if ok && s.Access == config.AccessOwner {
			s.Access = config.AccessList // adding someone means you want the list on
		}
	})
	if !ok {
		b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": T("Это ты 🙂", "That is you 🙂"), "reply_markup": removeKeyboard()}, nil)
		return
	}
	who := note
	if who == "" {
		who = strconv.FormatInt(id, 10)
	}
	b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "reply_markup": removeKeyboard(),
		"text": fmt.Sprintf(T("✅ %s теперь может пользоваться ботом. Пусть найдёт его и нажмёт «Старт».",
			"✅ %s can use the bot now. Ask them to open it and tap Start."), who)}, nil)
	b.showSettings(ctx, chat, 0)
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
		if u.UserID == b.snapshot().Owner {
			b.savePerson(ctx, chat, u.UserID, "")
			return true
		}
		b.askNote(ctx, chat, u.UserID, truncRunes(strings.ReplaceAll(name, ":", " "), 60))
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
	if strings.HasPrefix(what, "note:") {
		parts := strings.SplitN(what, ":", 3)
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		note := text
		if note == "-" && len(parts) == 3 {
			note = parts[2]
		}
		if r := []rune(note); len(r) > 60 {
			note = string(r[:60])
		}
		if note == "" || note == "-" {
			b.tg.Send(ctx, chat, T("Пришли подпись текстом: кто это.", "Send the note as text: who it is."), m.MessageID, nil)
			return true
		}
		b.savePerson(ctx, chat, id, note)
		return true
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
		p, ok := config.ParsePerson(text)
		if !ok {
			b.tg.Send(ctx, chat, T("Нажми «Выбрать из контактов» внизу или пришли ID и подпись: 123456789 Мама", "Tap \"Pick from contacts\" below or send an ID and a note: 123456789 Mom"), m.MessageID, nil)
			return true
		}
		if p.Note == "" && p.ID != b.snapshot().Owner {
			b.askNote(ctx, chat, p.ID, "")
			return true
		}
		b.savePerson(ctx, chat, p.ID, p.Note)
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
