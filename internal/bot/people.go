package bot

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// Экран «Кто пользуется»: список по страницам. У каждого номер, кнопка с номером открывает человека,
// а «Найти» ищет по номеру, имени или Telegram ID.

const (
	peoplePage = 10
	foundMax   = 20
)

func personName(ctx context.Context, p config.Person) string {
	if p.Note == "" {
		return T(ctx, "без подписи", "no note")
	}
	return p.Note
}

func personLine(ctx context.Context, p config.Person) string {
	return fmt.Sprintf("\n<b>%d.</b> %s · <code>%d</code> · %s", p.No, escape(personName(ctx, p)), p.ID, termName(ctx, p))
}

func (b *Bot) showPeople(ctx context.Context, chat, msg int64, page int, notice string) {
	s := b.snapshot()
	s.Invites = s.LiveInvites(time.Now())
	text := notice + T(ctx, "<b>👥 Кто пользуется ботом</b>\n\n", "<b>👥 Who may use the bot</b>\n\n")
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
	kb := &Keyboard{Rows: [][]Button{
		{modeButton(s.Access, config.AccessOwner, T(ctx, "Только я", "Only me")), modeButton(s.Access, config.AccessList, T(ctx, "Я и список", "Me and the list"))},
		{modeButton(s.Access, config.AccessAll, T(ctx, "Все", "Everyone"))},
	}}
	if n := len(s.People); n > 0 {
		pages := (n + peoplePage - 1) / peoplePage
		page = min(max(page, 0), pages-1)
		text += fmt.Sprintf(T(ctx, "\n\n<b>Список, всего %d:</b>", "\n\n<b>The list, %d in all:</b>"), n)
		var row []Button
		for _, p := range s.People[page*peoplePage : min(n, (page+1)*peoplePage)] {
			text += personLine(ctx, p)
			if row = append(row, btn(strconv.Itoa(p.No), "set:edit:"+itoa(p.ID))); len(row) == 5 {
				kb.Rows, row = append(kb.Rows, row), nil
			}
		}
		if row != nil {
			kb.Rows = append(kb.Rows, row)
		}
		text += T(ctx, "\n\nНажми номер, чтобы продлить, подписать или убрать человека.", "\n\nTap a number to extend, rename or remove the person.")
		if s.Access != config.AccessList {
			text += T(ctx, "\n<i>Список сейчас не действует: включи «Я и список».</i>", "\n<i>The list is not in use now: turn on \"Me and the list\".</i>")
		}
		if pages > 1 {
			to := func(p int) string { return "set:people:" + strconv.Itoa((p+pages)%pages) }
			kb.Rows = append(kb.Rows, []Button{btn("◀️", to(page-1)), btn(fmt.Sprintf("%d / %d", page+1, pages), to(page)), btn("▶️", to(page+1))})
		}
		kb.Rows = append(kb.Rows, []Button{btn(T(ctx, "🔎 Найти человека", "🔎 Find a person"), "set:find")})
	}
	if n := len(s.Invites); n > 0 {
		kb.Rows = append(kb.Rows, []Button{btn(fmt.Sprintf(T(ctx, "⏳ Ссылки ждут: %d", "⏳ Links waiting: %d"), n), "set:links")})
	}
	kb.Rows = append(kb.Rows,
		[]Button{btn(T(ctx, "🔗 Пригласить по ссылке", "🔗 Invite with a link"), "set:invite")},
		[]Button{btn(T(ctx, "➕ Добавить человека", "➕ Add a person"), "set:add")}, backRow(ctx))
	b.tg.Edit(ctx, chat, msg, text, kb)
}

// showLinks: приглашения, по которым ещё можно войти.
func (b *Bot) showLinks(ctx context.Context, chat, msg int64) {
	s := b.snapshot()
	s.Invites = s.LiveInvites(time.Now())
	if len(s.Invites) == 0 {
		b.showPeople(ctx, chat, msg, 0, "")
		return
	}
	text := T(ctx, "<b>Ссылки ждут</b>", "<b>Links waiting</b>")
	if s.Access == config.AccessOwner {
		text += T(ctx, "\n<i>Пока стоит «Только я», ссылки не работают.</i>", "\n<i>While \"Only me\" is on, the links do not work.</i>")
	}
	kb := &Keyboard{}
	for _, i := range s.Invites {
		text += fmt.Sprintf(T(ctx, "\n• %s · доступ %s · ссылка до %s · вошли %d из %d", "\n• %s · access %s · link until %s · came in: %d of %d"), escape(i.Note), daysName(ctx, i.Days), dateName(i.Until), len(i.By), i.Limit())
		kb.Rows = append(kb.Rows, []Button{btn(T(ctx, "✖️ Отозвать: ", "✖️ Revoke: ")+truncRunes(i.Note, 24), "set:unlink:"+i.ID())})
	}
	kb.Rows = append(kb.Rows, peopleRow(ctx))
	b.tg.Edit(ctx, chat, msg, text, kb)
}

func (b *Bot) askFind(ctx context.Context, chat, msg int64) {
	b.setWait(chat, "find")
	b.tg.Edit(ctx, chat, msg, T(ctx, "Кого найти? Пришли что-то одно:\n• номер из списка: <code>7</code>\n• имя или его часть: <code>Аня</code>\n• Telegram ID: <code>123456789</code>",
		"Who to find? Send one of these:\n• the number in the list: <code>7</code>\n• the name or a part of it: <code>Anna</code>\n• the Telegram ID: <code>123456789</code>"),
		&Keyboard{Rows: [][]Button{peopleRow(ctx)}})
}

// find: хозяин прислал номер, имя или ID.
func (b *Bot) find(ctx context.Context, chat, msg int64, q string) {
	s := b.snapshot()
	got := s.SearchPeople(q)
	switch len(got) {
	case 0: // ждём дальше: можно сразу написать ещё раз
		b.tg.Send(ctx, chat, T(ctx, "Никого не нашёл. Пришли номер, имя или Telegram ID ещё раз.", "Nobody found. Send the number, the name or the Telegram ID again."), msg, &Keyboard{Rows: [][]Button{peopleRow(ctx)}})
		return
	case 1:
		b.setWait(chat, "")
		b.showPerson(ctx, chat, 0, got[0].ID)
		return
	}
	text := fmt.Sprintf(T(ctx, "<b>Нашёл: %d</b>", "<b>Found: %d</b>"), len(got))
	if len(got) > foundMax {
		got = got[:foundMax]
		text += fmt.Sprintf(T(ctx, "\nПоказываю первых %d, напиши имя точнее.", "\nShowing the first %d, write more of the name."), foundMax)
	}
	kb := &Keyboard{}
	var row []Button
	for _, p := range got {
		text += personLine(ctx, p)
		if row = append(row, btn(strconv.Itoa(p.No), "set:edit:"+itoa(p.ID))); len(row) == 5 {
			kb.Rows, row = append(kb.Rows, row), nil
		}
	}
	if row != nil {
		kb.Rows = append(kb.Rows, row)
	}
	kb.Rows = append(kb.Rows, peopleRow(ctx))
	b.tg.Send(ctx, chat, text, 0, kb)
}

// showPerson: один человек из списка. msg == 0 - новым сообщением.
func (b *Bot) showPerson(ctx context.Context, chat, msg, id int64) {
	s := b.snapshot()
	p, ok := s.Find(id)
	if !ok {
		if msg != 0 {
			b.showPeople(ctx, chat, msg, 0, "")
		}
		return
	}
	page := 0
	for i := range s.People {
		if s.People[i].ID == id {
			page = i / peoplePage
		}
	}
	pid := itoa(id)
	kb := &Keyboard{Rows: append(daysRows(ctx, "set:term:"+pid+":"),
		[]Button{btn(T(ctx, "✏️ Подпись", "✏️ Note"), "set:note:"+pid), btn(T(ctx, "🗑 Убрать", "🗑 Remove"), "set:del:"+pid)},
		[]Button{btn(T(ctx, "⬅️ Назад", "⬅️ Back"), "set:people:"+strconv.Itoa(page))})}
	text := fmt.Sprintf(T(ctx, "<b>%d. %s</b> · <code>%d</code>\nДоступ: %s\n\nНовый срок считается с этой минуты:", "<b>%d. %s</b> · <code>%d</code>\nAccess: %s\n\nA new time starts from this minute:"),
		p.No, escape(personName(ctx, p)), id, termName(ctx, p))
	if msg == 0 {
		b.tg.Send(ctx, chat, text, 0, kb)
		return
	}
	b.tg.Edit(ctx, chat, msg, text, kb)
}
