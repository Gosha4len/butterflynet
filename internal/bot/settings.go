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
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Gosha4len/butterflynet/internal/config"
)

const shareRequestID = 7

func (b *Bot) snapshot() config.Settings {
	b.smu.Lock()
	defer b.smu.Unlock()
	s := *b.settings
	s.People = append([]config.Person(nil), b.settings.People...)
	s.Invites = slices.Clone(s.Invites)
	s.Langs = maps.Clone(s.Langs)
	return s
}

// change edits the settings under the lock and saves them.
func (b *Bot) change(f func(s *config.Settings)) error {
	b.smu.Lock()
	defer b.smu.Unlock()
	next := *b.settings
	next.People = append([]config.Person(nil), b.settings.People...)
	next.Invites = slices.Clone(next.Invites)
	next.Langs = maps.Clone(next.Langs)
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

func (b *Bot) settingsMenu(ctx context.Context) (string, *Keyboard) {
	s := b.snapshot()
	var me struct {
		FirstName string `json:"first_name"`
		Username  string `json:"username"`
	}
	b.tg.Call(ctx, "getMe", nil, &me)
	lang := "Русский"
	if s.Lang == "en" {
		lang = "English"
	}
	text := fmt.Sprintf(T(ctx,
		"<b>⚙️ Настройки</b>\n\nИмя: <b>%s</b>\nАдрес: @%s\nЯзык: %s\nКачество до: %dp\nКто пользуется: %s\nБольшие файлы: %s",
		"<b>⚙️ Settings</b>\n\nName: <b>%s</b>\nAddress: @%s\nLanguage: %s\nQuality up to: %dp\nWho may use it: %s\nBig files: %s"),
		escape(me.FirstName), escape(me.Username), lang, s.MaxP, accessLine(ctx, &s), config.KeepName(s.KeepHours, langOf(ctx)))
	kb := &Keyboard{Rows: [][]Button{
		{btn(T(ctx, "✏️ Имя", "✏️ Name"), "set:name"), btn(T(ctx, "🖼 Аватарка", "🖼 Photo"), "set:photo")},
		{btn(T(ctx, "📝 Описание", "📝 Description"), "set:desc"), btn(T(ctx, "🌐 Язык", "🌐 Language"), "set:lang")},
		{btn(T(ctx, "👥 Кто пользуется", "👥 Who may use it"), "set:people"), btn(T(ctx, "🎞 Качество", "🎞 Quality"), "set:q")},
		{btn(T(ctx, "🔗 Сменить @адрес", "🔗 Change @address"), "set:user")},
		{btn(T(ctx, "🗂 Хранение файлов", "🗂 Keeping files"), "set:keep")},
		{btn(T(ctx, "✖️ Закрыть", "✖️ Close"), "set:close")},
	}}
	return text, kb
}

// showSettings sends the menu, or redraws it in place when msg != 0.
func (b *Bot) showSettings(ctx context.Context, chat, msg int64) {
	text, kb := b.settingsMenu(ctx)
	if msg != 0 {
		b.tg.Edit(ctx, chat, msg, text, kb)
		return
	}
	b.tg.Send(ctx, chat, text, 0, kb)
}

func backRow(ctx context.Context) []Button {
	return []Button{btn(T(ctx, "⬅️ Назад", "⬅️ Back"), "set:menu")}
}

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
		b.tg.Edit(ctx, chat, msg, T(ctx, "Пришли новое имя бота (до 64 знаков). Его видно в списке чатов.",
			"Send the new bot name (up to 64 characters). It shows in the chat list."), &Keyboard{Rows: [][]Button{backRow(ctx)}})
	case "desc":
		b.setWait(chat, "desc")
		b.tg.Edit(ctx, chat, msg, T(ctx, "Пришли описание (до 120 знаков). Его видно в профиле бота и в пустом чате с ним.\nЧтобы убрать, пришли «-».",
			"Send a description (up to 120 characters). It shows in the bot profile and in an empty chat.\nSend \"-\" to remove it."),
			&Keyboard{Rows: [][]Button{backRow(ctx)}})
	case "photo":
		b.setWait(chat, "photo")
		b.tg.Edit(ctx, chat, msg, T(ctx, "Пришли картинку для аватарки (как фото, не файлом).",
			"Send a picture for the avatar (as a photo, not as a file)."),
			&Keyboard{Rows: [][]Button{{btn(T(ctx, "🗑 Убрать аватарку", "🗑 Remove the avatar"), "set:nophoto")}, backRow(ctx)}})
	case "nophoto":
		b.setWait(chat, "")
		if err := b.tg.Call(ctx, "removeMyProfilePhoto", map[string]any{}, nil); err != nil {
			log.Printf("removeMyProfilePhoto: %v", err)
		}
		b.showSettings(ctx, chat, msg)
	case "lang":
		if arg(1) == "" {
			b.tg.Edit(ctx, chat, msg, "🌐", &Keyboard{Rows: [][]Button{
				{btn("Русский", "set:lang:ru"), btn("English", "set:lang:en")}, backRow(ctx)}})
			return
		}
		l := arg(1)
		if l != "en" {
			l = "ru"
		}
		b.setUserLang(ctx, cq.From.ID, chat, l)
		ctx = withLang(ctx, l)
		b.showSettings(ctx, chat, msg)
	case "q":
		if arg(1) == "" {
			var row []Button
			for _, p := range []int{480, 720, 1080, 1440, 2160} {
				row = append(row, btn(strconv.Itoa(p)+"p", "set:q:"+strconv.Itoa(p)))
			}
			b.tg.Edit(ctx, chat, msg, T(ctx, "Самое высокое качество видео, которое показывать в кнопках.\nВыше 1080 файлы часто не влезают в лимит Telegram (50 МБ).",
				"The highest video quality to offer in the buttons.\nAbove 1080 files often do not fit the Telegram limit (50 MB)."),
				&Keyboard{Rows: [][]Button{row, backRow(ctx)}})
			return
		}
		p, err := strconv.Atoi(arg(1))
		if err == nil && p >= 144 && p <= 4320 {
			b.change(func(s *config.Settings) { s.MaxP = p })
			b.cfg.MaxP = p
		}
		b.showSettings(ctx, chat, msg)
	case "keep":
		if arg(1) == "own" {
			b.setWait(chat, "keep")
			b.tg.Edit(ctx, chat, msg, T(ctx, "Напиши срок, например: 6 часов, 3 дня, 2 недели. Самое большее 30 дней.",
				"Write how long, like: 6 hours, 3 days, 2 weeks. At most 30 days."), &Keyboard{Rows: [][]Button{backRow(ctx)}})
			return
		}
		if n, err := strconv.Atoi(arg(1)); err == nil && n >= 0 && n <= config.KeepMax {
			b.setKeep(n)
			b.showSettings(ctx, chat, msg)
			return
		}
		b.setWait(chat, "")
		cur := b.snapshot().KeepHours
		name := func(h int) string {
			n := config.KeepName(h, langOf(ctx))
			if h == cur {
				n = "✅ " + n
			}
			return n
		}
		var row []Button
		kb := &Keyboard{}
		for _, h := range config.KeepChoices {
			if row = append(row, btn(name(h), "set:keep:"+strconv.Itoa(h))); len(row) == 2 {
				kb.Rows, row = append(kb.Rows, row), nil
			}
		}
		kb.Rows = append(kb.Rows, []Button{btn(T(ctx, "✏️ Свой срок", "✏️ Your own"), "set:keep:own"), btn(name(0), "set:keep:0")}, backRow(ctx))
		b.tg.Edit(ctx, chat, msg, T(ctx, "Сколько хранить на компьютере скачанные файлы больше 20 МБ?\n\nПока файл хранится, под ним работают кнопки: обрезать, кружок, гифка, звук. Файлы поменьше хранить не нужно, их Telegram отдаёт сам. Всего займёт не больше 5 ГБ, потом удаляются самые старые.",
			"How long to keep downloaded files over 20 MB on the computer?\n\nWhile a file is kept, its buttons work: cut, circle, GIF, sound. Smaller files need no copy, Telegram gives them back. It takes 5 GB at most, then the oldest are deleted."), kb)
	case "people":
		b.setWait(chat, "")
		b.showPeople(ctx, chat, msg)
	case "mode":
		mode := arg(1)
		if mode == config.AccessOwner || mode == config.AccessList || mode == config.AccessAll {
			b.change(func(s *config.Settings) { s.Access = mode })
		}
		b.showPeople(ctx, chat, msg)
	case "add":
		b.askPerson(ctx, chat)
	case "invite":
		days, err := strconv.Atoi(arg(1))
		if err != nil || !slices.Contains(config.AccessDays, days) {
			b.askInvite(ctx, chat, msg)
			return
		}
		b.makeInvite(ctx, chat, msg, days)
	case "unlink":
		b.change(func(s *config.Settings) { s.RevokeInvite(arg(1)) })
		b.showPeople(ctx, chat, msg)
	case "term":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		if days, err := strconv.Atoi(arg(2)); err == nil && slices.Contains(config.AccessDays, days) {
			b.change(func(s *config.Settings) { s.SetTerm(id, days, time.Now()) })
		}
		b.showPerson(ctx, chat, msg, id)
	case "edit":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		b.setWait(chat, "")
		b.showPerson(ctx, chat, msg, id)
	case "note":
		id, _ := strconv.ParseInt(arg(1), 10, 64)
		if id > 0 {
			b.setWait(chat, "rename:"+strconv.FormatInt(id, 10))
			b.tg.Send(ctx, chat, fmt.Sprintf(T(ctx, "Пришли новую подпись для %d (кто это, до 60 знаков).", "Send a new note for %d (who it is, up to 60 characters)."), id), 0, nil)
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
		b.tg.Edit(ctx, chat, msg, fmt.Sprintf(T(ctx,
			"@адрес Telegram даёт менять только в @BotFather:\n1. Открой @BotFather и нажми <b>Open</b> (или напиши /mybots).\n2. Выбери @%s.\n3. Bot Settings → Edit Username (по-русски может быть «Изменить имя пользователя»).\n4. Новый адрес должен кончаться на <code>bot</code>.",
			"Telegram lets you change the @address only in @BotFather:\n1. Open @BotFather and tap <b>Open</b> (or send /mybots).\n2. Pick @%s.\n3. Bot Settings → Edit Username.\n4. The new address must end in <code>bot</code>."), escape(me.Username)),
			&Keyboard{Rows: [][]Button{backRow(ctx)}})
	}
}

// accessLine is the short form for the main settings screen.
func accessLine(ctx context.Context, s *config.Settings) string {
	switch s.Access {
	case config.AccessAll:
		return T(ctx, "все", "everyone")
	case config.AccessList:
		return fmt.Sprintf(T(ctx, "ты и список (%d)", "you and the list (%d)"), len(s.People))
	}
	return T(ctx, "только ты", "only you")
}

func modeButton(cur, mode, text string) Button {
	if cur == mode {
		text = "✅ " + text
	}
	return btn(text, "set:mode:"+mode)
}

func (b *Bot) showPeople(ctx context.Context, chat, msg int64) {
	s := b.snapshot()
	text := T(ctx, "<b>👥 Кто пользуется ботом</b>\n\n", "<b>👥 Who may use the bot</b>\n\n")
	switch s.Access {
	case config.AccessOwner:
		text += T(ctx, "Сейчас: <b>только ты</b>. Остальных бот молча не замечает.", "Now: <b>only you</b>. The bot silently ignores everyone else.")
	case config.AccessList:
		text += T(ctx, "Сейчас: <b>ты и люди из списка</b>. Остальных бот молча не замечает.", "Now: <b>you and the people in the list</b>. The bot silently ignores everyone else.")
	case config.AccessAll:
		text += T(ctx, "Сейчас: <b>все</b>. Любой, кто найдёт бота, качает через твой компьютер и интернет.",
			"Now: <b>everyone</b>. Anyone who finds the bot downloads through your computer and internet.")
	}
	text += T(ctx, "\nНастройки всегда меняешь только ты.", "\nOnly you can change the settings.")
	if len(s.People) > 0 {
		text += T(ctx, "\n\n<b>Список:</b>", "\n\n<b>The list:</b>")
		for _, p := range s.People {
			note := p.Note
			if note == "" {
				note = T(ctx, "без подписи", "no note")
			}
			text += fmt.Sprintf("\n• %s · <code>%d</code> · %s", escape(note), p.ID, termName(ctx, p))
		}
		if s.Access != config.AccessList {
			text += T(ctx, "\n<i>Список сейчас не действует: включи «Я и список».</i>", "\n<i>The list is not in use now: turn on \"Me and the list\".</i>")
		}
	}
	s.DropInvites(time.Now())
	if len(s.Invites) > 0 {
		text += T(ctx, "\n\n<b>Ссылки ждут:</b>", "\n\n<b>Links waiting:</b>")
		for _, i := range s.Invites {
			text += fmt.Sprintf(T(ctx, "\n• %s · доступ %s · ссылка до %s", "\n• %s · access %s · link until %s"), escape(i.Note), daysName(ctx, i.Days), dateName(i.Until))
		}
		if s.Access == config.AccessOwner {
			text += T(ctx, "\n<i>Пока стоит «Только я», ссылки не работают.</i>", "\n<i>While \"Only me\" is on, the links do not work.</i>")
		}
	}
	kb := &Keyboard{Rows: [][]Button{
		{modeButton(s.Access, config.AccessOwner, T(ctx, "Только я", "Only me")), modeButton(s.Access, config.AccessList, T(ctx, "Я и список", "Me and the list"))},
		{modeButton(s.Access, config.AccessAll, T(ctx, "Все", "Everyone"))},
	}}
	for _, p := range s.People {
		label := p.Note
		if label == "" {
			label = strconv.FormatInt(p.ID, 10)
		}
		id := strconv.FormatInt(p.ID, 10)
		kb.Rows = append(kb.Rows, []Button{btn("👤 "+truncRunes(label, 24), "set:edit:"+id), btn("🗑", "set:del:"+id)})
	}
	for _, i := range s.Invites {
		kb.Rows = append(kb.Rows, []Button{btn(T(ctx, "✖️ Отозвать ссылку: ", "✖️ Revoke the link: ")+truncRunes(i.Note, 24), "set:unlink:"+i.ID())})
	}
	kb.Rows = append(kb.Rows, []Button{btn(T(ctx, "🔗 Пригласить по ссылке", "🔗 Invite with a link"), "set:invite")})
	kb.Rows = append(kb.Rows, []Button{btn(T(ctx, "➕ Добавить человека", "➕ Add a person"), "set:add")}, backRow(ctx))
	b.tg.Edit(ctx, chat, msg, text, kb)
}

func (b *Bot) setKeep(hours int) error {
	err := b.change(func(s *config.Settings) { s.KeepHours = hours })
	if err != nil {
		log.Printf("settings: %v", err)
	}
	b.sweep() // срок стал короче: лишнее удалить сразу
	return err
}

func removeKeyboard() map[string]any { return map[string]any{"remove_keyboard": true} }

func (b *Bot) askPerson(ctx context.Context, chat int64) {
	b.setWait(chat, "add")
	kb := map[string]any{
		"keyboard": [][]map[string]any{{{
			"text":          T(ctx, "👤 Выбрать из контактов", "👤 Pick from contacts"),
			"request_users": map[string]any{"request_id": shareRequestID, "user_is_bot": false, "max_quantity": 1, "request_name": true, "request_username": true},
		}}},
		"resize_keyboard": true, "one_time_keyboard": true,
	}
	b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "reply_markup": kb, "parse_mode": "HTML",
		"text": T(ctx, "Нажми кнопку внизу и выбери человека из контактов.\nИли пришли его Telegram ID и подпись, например:\n<code>123456789 Мама</code>",
			"Tap the button below and pick a person from your contacts.\nOr send their Telegram ID and a note, like:\n<code>123456789 Mom</code>")}, nil)
}

// askNote: after picking a person, the owner writes who it is.
func (b *Bot) askNote(ctx context.Context, chat, id int64, suggested string) {
	b.setWait(chat, "note:"+strconv.FormatInt(id, 10)+":"+suggested)
	text := fmt.Sprintf(T(ctx, "Как подписать <code>%d</code>? Пришли подпись (кто это, до 60 знаков).", "How to note <code>%d</code>? Send a note (who it is, up to 60 characters)."), id)
	if suggested != "" {
		text += fmt.Sprintf(T(ctx, "\nИли «-», чтобы оставить «%s».", "\nOr \"-\" to keep \"%s\"."), escape(suggested))
	}
	b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML", "reply_markup": removeKeyboard()}, nil)
}

func (b *Bot) savePerson(ctx context.Context, chat, id int64, note string) {
	b.setWait(chat, "")
	ok := false
	b.change(func(s *config.Settings) {
		ok = s.AddPerson(id, note)
		s.SetTerm(id, 0, time.Now()) // добавил сам: навсегда, срок ставится отдельно
		if ok && s.Access == config.AccessOwner {
			s.Access = config.AccessList // adding someone means you want the list on
		}
	})
	if !ok {
		b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": T(ctx, "Это ты 🙂", "That is you 🙂"), "reply_markup": removeKeyboard()}, nil)
		return
	}
	who := note
	if who == "" {
		who = strconv.FormatInt(id, 10)
	}
	b.tg.Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "reply_markup": removeKeyboard(),
		"text": fmt.Sprintf(T(ctx, "✅ %s теперь может пользоваться ботом. Пусть найдёт его и нажмёт «Старт».",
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
			b.tg.Send(ctx, chat, T(ctx, "❌ Telegram не принял: ", "❌ Telegram refused it: ")+escape(shortErr(err)), m.MessageID, nil)
			return
		}
		b.tg.Send(ctx, chat, T(ctx, "✅ Готово", "✅ Done"), m.MessageID, nil)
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
			b.tg.Send(ctx, chat, T(ctx, "Пришли подпись текстом: кто это.", "Send the note as text: who it is."), m.MessageID, nil)
			return true
		}
		b.savePerson(ctx, chat, id, note)
		return true
	}
	if strings.HasPrefix(what, "invite:") || strings.HasPrefix(what, "rename:") {
		if urlRe.MatchString(text) { // передумал и кинул ссылку на видео
			b.setWait(chat, "")
			return false
		}
		note := truncRunes(strings.Join(strings.Fields(text), " "), 60)
		if note == "" {
			b.tg.Send(ctx, chat, T(ctx, "Пришли имя текстом: кто это.", "Send the name as text: who it is."), m.MessageID, nil)
			return true
		}
		if strings.HasPrefix(what, "invite:") {
			b.inviteName(ctx, chat, note)
			return true
		}
		id, _ := strconv.ParseInt(strings.TrimPrefix(what, "rename:"), 10, 64)
		done(b.change(func(s *config.Settings) { // только подпись: срок доступа не трогаем
			if _, ok := s.Find(id); ok {
				s.AddPerson(id, note)
			}
		}))
		return true
	}
	switch what {
	case "keep":
		h, ok := config.ParseKeep(text)
		if !ok {
			b.tg.Send(ctx, chat, T(ctx, "Не понял срок. Напиши, например: 6 часов, 3 дня. Самое большее 30 дней.",
				"I did not get it. Write it like: 6 hours, 3 days. At most 30 days."), m.MessageID, nil)
			return true
		}
		done(b.setKeep(h))
	case "name":
		if text == "" || utf8.RuneCountInString(text) > 64 {
			b.tg.Send(ctx, chat, T(ctx, "Нужно от 1 до 64 знаков, пришли ещё раз.", "It must be 1 to 64 characters, send again."), m.MessageID, nil)
			return true
		}
		done(b.tg.Call(ctx, "setMyName", map[string]any{"name": text}, nil))
	case "desc":
		if text == "-" {
			text = ""
		}
		if utf8.RuneCountInString(text) > 120 {
			b.tg.Send(ctx, chat, T(ctx, "Длиннее 120 знаков, сократи.", "Longer than 120 characters, make it shorter."), m.MessageID, nil)
			return true
		}
		err := b.tg.Call(ctx, "setMyShortDescription", map[string]any{"short_description": text}, nil)
		if err == nil {
			err = b.tg.Call(ctx, "setMyDescription", map[string]any{"description": text}, nil)
		}
		for _, l := range []string{"ru", "en"} { // заготовки по языкам убрать, чтобы все видели новое описание
			b.tg.Call(ctx, "setMyShortDescription", map[string]any{"short_description": "", "language_code": l}, nil)
			b.tg.Call(ctx, "setMyDescription", map[string]any{"description": "", "language_code": l}, nil)
		}
		done(err)
	case "photo":
		if len(m.Photo) == 0 {
			b.tg.Send(ctx, chat, T(ctx, "Нужна картинка, отправленная как фото.", "I need a picture sent as a photo."), m.MessageID, nil)
			return true
		}
		done(b.setPhoto(ctx, m.Photo[len(m.Photo)-1].FileID))
	case "add":
		p, ok := config.ParsePerson(text)
		if !ok {
			b.tg.Send(ctx, chat, T(ctx, "Нажми «Выбрать из контактов» внизу или пришли ID и подпись: 123456789 Мама", "Tap \"Pick from contacts\" below or send an ID and a note: 123456789 Mom"), m.MessageID, nil)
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
