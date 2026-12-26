package bot

import (
	"context"
	"embed"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// Приглашения по ссылке t.me/бот?start=код. Создаёт и отзывает их только хозяин.
// Кто первый открыл ссылку, тот и вошёл, поэтому она на одного человека и живёт сутки.

//go:embed card/*.jpg
var cards embed.FS

var startRe = regexp.MustCompile(`^/start(?:@\w+)? ([A-Z2-7]{26,64})$`)

func startCode(m *Message) string {
	if m.From == nil || m.Chat.ID != m.From.ID { // только личный чат: в группе код увидят все
		return ""
	}
	if s := startRe.FindStringSubmatch(strings.TrimSpace(m.Text)); s != nil {
		return s[1]
	}
	return ""
}

func daysName(ctx context.Context, days int) string {
	switch days {
	case 0:
		return T(ctx, "навсегда", "forever")
	case 1:
		return T(ctx, "на день", "for a day")
	case 7:
		return T(ctx, "на неделю", "for a week")
	case 30:
		return T(ctx, "на месяц", "for a month")
	}
	return fmt.Sprintf(T(ctx, "на %d дн.", "for %d days"), days)
}

func dateName(at int64) string { return time.Unix(at, 0).Format("02.01.2006 15:04") }

func termName(ctx context.Context, p config.Person) string {
	switch {
	case p.Until == 0:
		return T(ctx, "навсегда", "forever")
	case !p.Active(time.Now()):
		return T(ctx, "срок вышел", "the time is over")
	}
	return T(ctx, "до ", "until ") + dateName(p.Until)
}

func daysRows(ctx context.Context, prefix string) [][]Button {
	var rows [][]Button
	for i, d := range config.AccessDays {
		if i%2 == 0 {
			rows = append(rows, nil)
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], btn(daysName(ctx, d), prefix+strconv.Itoa(d)))
	}
	return rows
}

func peopleRow(ctx context.Context) []Button {
	return []Button{btn(T(ctx, "⬅️ Назад", "⬅️ Back"), "set:people")}
}

// redeem: человек пришёл по ссылке. true - сообщение обработано.
// Неверный или старый код ничем себя не выдаёт: для чужих бот молчит, как всегда.
func (b *Bot) redeem(ctx context.Context, m *Message) bool {
	code := startCode(m)
	if code == "" {
		return false
	}
	now := time.Now()
	s := b.snapshot()
	inv, ok := s.FindInvite(code, now)
	if !ok {
		return false
	}
	id := m.From.ID
	ctx = withLang(ctx, b.langFor(m.From))
	if id == s.Owner {
		b.tg.Send(ctx, id, fmt.Sprintf(T(ctx, "Ссылка рабочая, она ждёт: %s. Тебе она не нужна, перешли её 🙂", "The link works, it is for: %s. You do not need it, pass it on 🙂"), escape(inv.Note)), 0, nil)
		return true
	}
	if p, in := s.Find(id); in && p.Until == 0 { // уже впущен навсегда: ссылку не тратим
		b.tg.Send(ctx, id, T(ctx, "У тебя уже есть доступ, просто кидай ссылку.", "You already have access, just send a link."), 0, nil)
		return true
	}
	var p config.Person
	if err := b.change(func(s *config.Settings) { p, ok = s.Redeem(code, id, now) }); err != nil {
		log.Printf("invite: %v", err)
		return true
	}
	if !ok { // второй успел раньше
		return false
	}
	hello := T(ctx, "✅ Доступ есть", "✅ You are in")
	if p.Until != 0 {
		hello += " " + termName(ctx, p)
	}
	b.tg.Send(ctx, id, hello+".\n\n"+escape(b.help(ctx, id)), 0, langKB())

	name := strings.TrimSpace(m.From.FirstName)
	if m.From.Username != "" {
		name += " @" + m.From.Username
	}
	octx := withLang(ctx, s.Lang)
	b.tg.Send(octx, s.Owner, fmt.Sprintf(T(octx, "👤 По приглашению «%s» есть вход.\nВ Telegram это: %s · <code>%d</code>\nДоступ: %s", "👤 The invite \"%s\" was used.\nIn Telegram: %s · <code>%d</code>\nAccess: %s"),
		escape(inv.Note), escape(name), id, termName(octx, p)), 0,
		&Keyboard{Rows: [][]Button{{btn(T(octx, "🗑 Убрать", "🗑 Remove"), "set:del:"+itoa(id)), btn(T(octx, "👥 Кто пользуется", "👥 Who may use it"), "set:people")}}})
	return true
}

// expired: знакомый человек, у которого вышел срок. Ему отвечаем, чужим нет.
func (b *Bot) expired(ctx context.Context, m *Message) {
	s := b.snapshot()
	if p, ok := s.Find(m.From.ID); ok && s.Access == config.AccessList && !p.Active(time.Now()) && m.Chat.ID == m.From.ID {
		ctx = withLang(ctx, b.langFor(m.From))
		b.tg.Send(ctx, m.Chat.ID, T(ctx, "⏳ Срок доступа закончился. Попроси хозяина бота продлить.", "⏳ Your access has ended. Ask the bot owner to extend it."), 0, nil)
	}
}

// askInvite: шаг первый, для кого ссылка.
func (b *Bot) askInvite(ctx context.Context, chat, msg int64) {
	b.setWait(chat, "invite:")
	b.tg.Edit(ctx, chat, msg, T(ctx, "Для кого приглашение? Напиши имя, чтобы потом знать, кто это. Например: Аня", "Who is the invite for? Write a name so you know later who it is. Like: Anna"),
		&Keyboard{Rows: [][]Button{peopleRow(ctx)}})
}

// inviteName: шаг второй, на сколько дать доступ.
func (b *Bot) inviteName(ctx context.Context, chat int64, note string) {
	b.setWait(chat, "invite:"+note)
	text := fmt.Sprintf(T(ctx, "<b>%s</b>: на сколько дать доступ? Срок пойдёт с момента входа.", "<b>%s</b>: how long to give access? The time starts when they come in."), escape(note))
	if b.snapshot().Access == config.AccessOwner {
		text += T(ctx, "\n\nСейчас бот отвечает только тебе. Вместе со ссылкой включу «Я и список».", "\n\nNow the bot answers only you. Together with the link I will turn on \"Me and the list\".")
	}
	b.tg.Send(ctx, chat, text, 0, &Keyboard{Rows: append(daysRows(ctx, "set:invite:"), peopleRow(ctx))})
}

// makeInvite: шаг третий, карточка со ссылкой, которую хозяин пересылает.
func (b *Bot) makeInvite(ctx context.Context, chat, msg int64, days int) {
	note, ok := strings.CutPrefix(b.waiting(chat), "invite:")
	if !ok || note == "" { // бот перезапускался или нажали старую кнопку
		b.askInvite(ctx, chat, msg)
		return
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := b.tg.Call(ctx, "getMe", nil, &me); err != nil || me.Username == "" {
		b.tg.Edit(ctx, chat, msg, T(ctx, "❌ Telegram сейчас не отвечает, попробуй ещё раз.", "❌ Telegram does not answer now, try again."), &Keyboard{Rows: append(daysRows(ctx, "set:invite:"), peopleRow(ctx))})
		return
	}
	b.setWait(chat, "")
	var code string
	var inv config.Invite
	err := b.change(func(s *config.Settings) {
		if code, inv, ok = s.NewInvite(note, days, time.Now()); ok && s.Access == config.AccessOwner {
			s.Access = config.AccessList
		}
	})
	if err != nil || !ok {
		if err != nil {
			log.Printf("invite: %v", err)
		}
		b.tg.Edit(ctx, chat, msg, T(ctx, "❌ Не получилось. Если ссылок уже много, отзови лишние.", "❌ It did not work. If there are many links already, revoke some."), &Keyboard{Rows: [][]Button{peopleRow(ctx)}})
		return
	}
	link := "https://t.me/" + me.Username + "?start=" + code
	text := fmt.Sprintf(T(ctx, "Тебе открыт доступ к боту @%s. Открой ссылку и нажми «Старт»:\n%s\n\nСсылка на одного человека, работает до %s.",
		"You are invited to the bot @%s. Open the link and tap Start:\n%s\n\nThe link is for one person and works until %s."), escape(me.Username), link, dateName(inv.Until))
	b.tg.Delete(ctx, chat, msg)
	if err := b.sendCard(ctx, chat, text); err != nil {
		log.Printf("invite card: %v", err)
		b.tg.Send(ctx, chat, text, 0, nil)
	}
	b.tg.Send(ctx, chat, fmt.Sprintf(T(ctx, "👆 Перешли это сообщение: <b>%s</b>, доступ %s.\nКто первый откроет ссылку, тот и войдёт, поэтому кидай её только лично. Когда по ней войдут, я напишу.",
		"👆 Forward this message: <b>%s</b>, access %s.\nWhoever opens the link first gets in, so send it only in private. I will tell you when it is used."), escape(note), daysName(ctx, days)), 0,
		&Keyboard{Rows: [][]Button{{btn(T(ctx, "✖️ Отозвать ссылку", "✖️ Revoke the link"), "set:unlink:"+inv.ID()), btn(T(ctx, "👥 Кто пользуется", "👥 Who may use it"), "set:people")}}})
}

func (b *Bot) sendCard(ctx context.Context, chat int64, caption string) error {
	name := "ru"
	if langOf(ctx) == "en" {
		name = "en"
	}
	data, err := cards.ReadFile("card/" + name + ".jpg")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(b.cfg.Work, "card*.jpg")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return b.tg.Upload(ctx, "sendPhoto", map[string]string{"chat_id": itoa(chat), "caption": caption, "parse_mode": "HTML"},
		[]FilePart{{Field: "photo", Path: f.Name()}}, nil)
}

// showPerson: один человек из списка, его срок и подпись.
func (b *Bot) showPerson(ctx context.Context, chat, msg, id int64) {
	s := b.snapshot()
	p, ok := s.Find(id)
	if !ok {
		b.showPeople(ctx, chat, msg)
		return
	}
	pid := itoa(id)
	rows := append(daysRows(ctx, "set:term:"+pid+":"),
		[]Button{btn(T(ctx, "✏️ Подпись", "✏️ Note"), "set:note:"+pid), btn(T(ctx, "🗑 Убрать", "🗑 Remove"), "set:del:"+pid)}, peopleRow(ctx))
	b.tg.Edit(ctx, chat, msg, fmt.Sprintf(T(ctx, "<b>%s</b> · <code>%d</code>\nДоступ: %s\n\nНовый срок считается с этой минуты:", "<b>%s</b> · <code>%d</code>\nAccess: %s\n\nA new time starts from this minute:"),
		escape(p.Note), id, termName(ctx, p)), &Keyboard{Rows: rows})
}
