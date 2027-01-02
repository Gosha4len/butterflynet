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
// Кто первый открыл ссылку, тот и вошёл. Сколько она живёт и сколько человек впустит, выбирает хозяин.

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

// cardTime: время для того, кому перешлют карточку. Часы компьютера с ботом ему ни о чём не говорят,
// он может быть в другой стране, поэтому пояс подписан.
func cardTime(ctx context.Context, at int64) string {
	t := time.Unix(at, 0).UTC()
	if langOf(ctx) == "en" {
		return t.Format("02.01.2006 15:04") + " UTC"
	}
	return t.Add(3*time.Hour).Format("02.01.2006 15:04") + " по Москве"
}

func hoursName(ctx context.Context, h int) string {
	switch h {
	case 1:
		return T(ctx, "1 час", "1 hour")
	case 24:
		return T(ctx, "сутки", "24 hours")
	case 168:
		return T(ctx, "неделя", "a week")
	}
	return fmt.Sprintf(T(ctx, "%d дня", "%d days"), h/24)
}

func peopleCount(ctx context.Context, n int) string {
	switch {
	case n == 1:
		return T(ctx, "1 человек", "1 person")
	case n < 5:
		return fmt.Sprintf(T(ctx, "%d человека", "%d people"), n)
	}
	return fmt.Sprintf(T(ctx, "%d человек", "%d people"), n)
}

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
// На выдуманный код бот молчит, как для всех чужих. Код, который выдавал хозяин, но уже недействующий, получает ответ.
func (b *Bot) redeem(ctx context.Context, m *Message) bool {
	code := startCode(m)
	if code == "" {
		return false
	}
	now := time.Now()
	s := b.snapshot()
	inv, ok := s.FindInvite(code, now)
	if !ok {
		return b.deadLink(ctx, m, code)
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
	if err := b.change(func(s *config.Settings) {
		p, ok = s.Redeem(code, id, truncRunes(strings.TrimSpace(m.From.FirstName), 30), now)
	}); err != nil {
		log.Printf("invite: %v", err)
		return true
	}
	if !ok { // место заняли раньше или этот человек по этой ссылке уже входил
		return b.deadLink(ctx, m, code)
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

// deadLink: человек пришёл по настоящей ссылке, но поздно. Тем, кто уже есть в списке, отвечаем как обычно.
func (b *Bot) deadLink(ctx context.Context, m *Message, code string) bool {
	s := b.snapshot()
	if _, in := s.Find(m.From.ID); in || b.can(m.From.ID) || !s.DeadInvite(code, time.Now()) && (s.Access == config.AccessOwner || !s.UsedInvite(code, m.From.ID)) {
		return false
	}
	ctx = withLang(ctx, b.langFor(m.From))
	b.tg.Send(ctx, m.Chat.ID, T(ctx, "😔 К сожалению, эта ссылка уже не действует. Попроси новую у того, кто её прислал.",
		"😔 Sorry, this link no longer works. Ask the person who sent it for a new one."), 0, nil)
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

// Шаги приглашения: одного или нескольких, сколько человек, как подписать, срок доступа, срок ссылки, карточка.
// Число людей и подпись бот держит в ожидании как «invite:3:Команда А», сроки лежат в кнопках.

func inviteBack(ctx context.Context, data string) []Button {
	return []Button{btn(T(ctx, "⬅️ Назад", "⬅️ Back"), data)}
}

// inviteWait: что уже выбрано. ok - есть и число людей, и подпись.
func (b *Bot) inviteWait(chat int64) (people int, note string, ok bool) {
	rest, ok := strings.CutPrefix(b.waiting(chat), "invite:")
	n, note, _ := strings.Cut(rest, ":")
	people, err := strconv.Atoi(n)
	return people, note, ok && err == nil && note != ""
}

// askInvite: первый вопрос, одного человека зовём или нескольких.
func (b *Bot) askInvite(ctx context.Context, chat, msg int64) {
	b.setWait(chat, "")
	b.tg.Edit(ctx, chat, msg, T(ctx, "<b>Кого пригласить?</b>\n\n👤 <b>Одного человека</b>: ссылка сработает один раз.\n👥 <b>Несколько человек</b>: одна ссылка на всю компанию.",
		"<b>Who to invite?</b>\n\n👤 <b>One person</b>: the link works once.\n👥 <b>Several people</b>: one link for the whole group."),
		&Keyboard{Rows: [][]Button{{btn(T(ctx, "👤 Одного человека", "👤 One person"), "set:invite:p1")},
			{btn(T(ctx, "👥 Несколько человек", "👥 Several people"), "set:invite:many")}, peopleRow(ctx)}})
}

func (b *Bot) inviteMany(ctx context.Context, chat, msg int64) {
	b.setWait(chat, "")
	var row []Button
	for _, n := range config.LinkPeople {
		if n > 1 {
			row = append(row, btn(strconv.Itoa(n), "set:invite:p"+strconv.Itoa(n)))
		}
	}
	b.tg.Edit(ctx, chat, msg, T(ctx, "Сколько человек сможет войти по этой ссылке?", "How many people can come in with this link?"),
		&Keyboard{Rows: [][]Button{row, inviteBack(ctx, "set:invite")}})
}

// inviteAskName: как подписать человека или компанию.
func (b *Bot) inviteAskName(ctx context.Context, chat, msg int64, people int) {
	b.setWait(chat, "invite:"+strconv.Itoa(people)+":")
	text, back := T(ctx, "Напиши, кто это. Например: Аня\n\nПодпись видишь только ты, чтобы потом не запутаться в списке.",
		"Write who it is. Like: Anna\n\nOnly you see this note, so you do not get lost in the list."), "set:invite"
	if people > 1 {
		text, back = T(ctx, "Напиши, как назвать эту компанию. Например: Команда А\n\nНазвание видишь только ты. В списке к нему добавится имя каждого из Telegram.",
			"Write a name for this group. Like: Team A\n\nOnly you see it. In the list it comes with everyone's name from Telegram."), "set:invite:many"
	}
	b.tg.Edit(ctx, chat, msg, text, &Keyboard{Rows: [][]Button{inviteBack(ctx, back)}})
}

// inviteName: подпись получена, теперь на сколько дать доступ.
func (b *Bot) inviteName(ctx context.Context, chat int64, note string) {
	rest := strings.TrimPrefix(b.waiting(chat), "invite:")
	n, _, _ := strings.Cut(rest, ":")
	people, _ := strconv.Atoi(n)
	people = max(people, 1)
	b.setWait(chat, "invite:"+strconv.Itoa(people)+":"+note)
	text := fmt.Sprintf(T(ctx, "<b>%s</b> · %s\n\nНа сколько дать доступ к боту? Срок пойдёт с момента входа.", "<b>%s</b> · %s\n\nHow long may they use the bot? The time starts when they come in."),
		escape(note), peopleCount(ctx, people))
	if b.snapshot().Access == config.AccessOwner {
		text += T(ctx, "\n\nСейчас бот отвечает только тебе. Вместе со ссылкой включу «Я и список».", "\n\nNow the bot answers only you. Together with the link I will turn on \"Me and the list\".")
	}
	b.tg.Send(ctx, chat, text, 0, &Keyboard{Rows: append(daysRows(ctx, "set:invite:"), inviteBack(ctx, "set:invite:p"+strconv.Itoa(people)))})
}

// inviteLink: сколько живёт сама ссылка.
func (b *Bot) inviteLink(ctx context.Context, chat, msg int64, days, hours int) {
	people, note, ok := b.inviteWait(chat)
	if !ok { // бот перезапускался или нажали старую кнопку
		b.askInvite(ctx, chat, msg)
		return
	}
	data := func(h int) string { return fmt.Sprintf("set:invite:%d:%d", days, h) }
	var life []Button
	for _, h := range config.LinkHours {
		text := hoursName(ctx, h)
		if h == hours {
			text = "✅ " + text
		}
		life = append(life, btn(text, data(h)))
	}
	b.tg.Edit(ctx, chat, msg, fmt.Sprintf(T(ctx, "<b>%s</b> · %s · доступ %s\n\nСколько будет действовать сама ссылка? Кто не успеет, по ней уже не войдёт.",
		"<b>%s</b> · %s · access %s\n\nHow long should the link itself work? Whoever is late will not get in."),
		escape(note), peopleCount(ctx, people), daysName(ctx, days)),
		&Keyboard{Rows: [][]Button{life[:2], life[2:],
			{btn(T(ctx, "🔗 Создать ссылку", "🔗 Create the link"), data(hours)+":go")}, peopleRow(ctx)}})
}

// makeInvite: последний шаг, карточка со ссылкой, которую хозяин пересылает.
func (b *Bot) makeInvite(ctx context.Context, chat, msg int64, days, hours int) {
	people, note, ok := b.inviteWait(chat)
	if !ok { // бот перезапускался или нажали старую кнопку
		b.askInvite(ctx, chat, msg)
		return
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := b.tg.Call(ctx, "getMe", nil, &me); err != nil || me.Username == "" {
		b.tg.Edit(ctx, chat, msg, T(ctx, "❌ Telegram сейчас не отвечает, попробуй ещё раз.", "❌ Telegram does not answer now, try again."), &Keyboard{Rows: [][]Button{{btn(T(ctx, "🔗 Создать ссылку", "🔗 Create the link"), fmt.Sprintf("set:invite:%d:%d:go", days, hours))}, peopleRow(ctx)}})
		return
	}
	b.setWait(chat, "")
	var code string
	var inv config.Invite
	err := b.change(func(s *config.Settings) {
		if code, inv, ok = s.NewInvite(note, days, hours, people, time.Now()); ok && s.Access == config.AccessOwner {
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
	text := fmt.Sprintf(T(ctx, "Тебе открыт доступ к боту @%s. Открой ссылку и нажми «Старт»:\n%s\n\nСсылка работает до %s, по ней войдёт: %s.",
		"You are invited to the bot @%s. Open the link and tap Start:\n%s\n\nThe link works until %s and lets in: %s."), escape(me.Username), link, cardTime(ctx, inv.Until), peopleCount(ctx, people))
	b.tg.Delete(ctx, chat, msg)
	if err := b.sendCard(ctx, chat, text); err != nil {
		log.Printf("invite card: %v", err)
		b.tg.Send(ctx, chat, text, 0, nil)
	}
	b.tg.Send(ctx, chat, fmt.Sprintf(T(ctx, "👆 Перешли это сообщение: <b>%s</b>, доступ %s.\nСсылка действует: %s, по ней войдёт: %s.\nКто первый откроет, тот и войдёт, поэтому кидай её только своим. О каждом входе я напишу.",
		"👆 Forward this message: <b>%s</b>, access %s.\nThe link works for: %s, it lets in: %s.\nWhoever opens it first gets in, so send it only to your people. I will tell you about everyone who comes in."), escape(note), daysName(ctx, days), hoursName(ctx, hours), peopleCount(ctx, people)), 0,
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
