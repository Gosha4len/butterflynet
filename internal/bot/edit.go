package bot

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Действия, для которых человек должен что-то написать: обрезка и гифка (время),
// подпись трека (название, исполнитель, обложка). Бот задаёт вопрос и ждёт ответа в этом чате.

const gifMax = 30 // гифка длиннее уже тяжёлая

type edit struct {
	src  *TGFile
	what string // вид файла, как в mediaOf
	kind string // t - обрезать, g - гифка, e - подписать
	ask  int64  // сообщение с вопросом
	at   time.Time
}

func (b *Bot) putEdit(chat int64, e *edit) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.edits == nil {
		b.edits = map[int64]*edit{}
	}
	b.edits[chat] = e
}

func (b *Bot) takeEdit(chat int64) *edit {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.edits[chat]
	delete(b.edits, chat)
	if e == nil || time.Since(e.at) > pendingTTL {
		return nil
	}
	return e
}

func (b *Bot) askEdit(ctx context.Context, chat, replyTo int64, e *edit) {
	b.setWait(chat, "")
	if old := b.takeEdit(chat); old != nil {
		b.tg.Delete(ctx, chat, old.ask)
	}
	long := ""
	if e.src.Duration > 0 {
		long = fmt.Sprintf(T(ctx, "Длина %s. ", "It is %s long. "), hms(e.src.Duration))
	}
	var text string
	switch e.kind {
	case "e":
		text = T(ctx, "Напиши исполнителя и название через дефис:\n<code>Исполнитель - Название</code>\n\nИли пришли картинку, она станет обложкой. Можно картинку с подписью: поменяю всё сразу.",
			"Write the artist and the title with a hyphen:\n<code>Artist - Title</code>\n\nOr send a picture for the cover. A picture with a caption changes everything at once.")
	case "g":
		text = "🎞 " + long + fmt.Sprintf(T(ctx, "Какой кусок сделать гифкой? До %d секунд. Напиши начало и конец, например:\n<code>0:05 0:12</code>",
			"Which part goes into the GIF? Up to %d seconds. Write the start and the end, like:\n<code>0:05 0:12</code>"), gifMax)
	default:
		text = "✂️ " + long + T(ctx, "Какой кусок оставить? Напиши начало и конец, например:\n<code>0:45 1:15</code>",
			"Which part do we keep? Write the start and the end, like:\n<code>0:45 1:15</code>")
	}
	id, err := b.tg.Send(ctx, chat, text, replyTo, &Keyboard{Rows: [][]Button{{btn(T(ctx, "✖️ Отмена", "✖️ Cancel"), "ed:x")}}})
	if err != nil {
		return
	}
	e.ask, e.at = id, time.Now()
	b.putEdit(chat, e)
}

// editInput: ответ на вопрос бота. false - это не ответ, разбираем сообщение как обычно.
func (b *Bot) editInput(ctx context.Context, m *Message) bool {
	chat := m.Chat.ID
	e := b.takeEdit(chat)
	if e == nil {
		return false
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = strings.TrimSpace(m.Caption)
	}
	drop := func() bool { // человек передумал и прислал другое
		b.tg.Delete(ctx, chat, e.ask)
		return false
	}
	if f, _ := mediaOf(m); f != nil || urlRe.MatchString(text) {
		return drop()
	}
	job := convJob{kind: e.kind}
	if e.kind == "e" {
		job.artist, job.title = splitName(text)
		if n := len(m.Photo); n > 0 {
			job.cover = m.Photo[n-1].FileID
		}
		if job.title == "" && job.cover == "" {
			return drop()
		}
	} else {
		from, to, ok := parseRange(text)
		if !ok {
			if !strings.ContainsAny(text, "0123456789") {
				return drop()
			}
			b.tg.Send(ctx, chat, T(ctx, "Не понял время. Напиши начало и конец, например: 0:45 1:15",
				"I did not get the time. Write the start and the end, like: 0:45 1:15"), m.MessageID, nil)
			b.putEdit(chat, e)
			return true
		}
		d := e.src.Duration
		if (d > 0 && from >= d) || (to > 0 && to <= from) {
			b.tg.Send(ctx, chat, T(ctx, "Такого куска нет: конец должен быть позже начала, а начало внутри файла.",
				"There is no such part: the end must come after the start, and the start must be inside the file."), m.MessageID, nil)
			b.putEdit(chat, e)
			return true
		}
		if d > 0 && (to == 0 || to > d) {
			to = d
		}
		if e.kind == "g" && (to == 0 || to-from > gifMax) {
			to = from + gifMax
		}
		job.from, job.to = from, to
	}
	b.tg.Edit(ctx, chat, e.ask, T(ctx, "⏳ Делаю…", "⏳ Working…"), nil)
	err := b.convert(ctx, chat, e.src, e.what, job)
	b.tg.Delete(ctx, chat, e.ask)
	if err != nil {
		b.convertFail(ctx, chat, e.kind, err)
	}
	return true
}

// splitName: «Исполнитель - Название»; без дефиса это только название.
func splitName(s string) (artist, title string) {
	s = strings.Join(strings.Fields(s), " ")
	for _, sep := range []string{" - ", " – ", " \u2014 "} {
		if a, t, ok := strings.Cut(s, sep); ok && strings.TrimSpace(t) != "" {
			return truncRunes(strings.TrimSpace(a), 100), truncRunes(strings.TrimSpace(t), 100)
		}
	}
	return "", truncRunes(s, 100)
}

const timePat = `(\d{1,5}(?:[:.]\d{1,2}){0,2})(?:\s*(?:сек|sec|s\b)\p{L}*\.?)?`

var rangeRe = regexp.MustCompile(`(?i)^(?:с|со|от|from)?\s*` + timePat +
	`(?:\s*(?:-|–|\x{2014}|,|;|до|по|to|till|until|\s)\s*` + timePat + `)?$`)

// parseRange: «0:45 1:15», «с 0:45 до 1:15», «45-75». to = 0, если конец не назвали.
func parseRange(s string) (from, to int, ok bool) {
	m := rangeRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0, false
	}
	from = seconds(m[1])
	if m[2] == "" {
		return from, 0, true
	}
	if to = seconds(m[2]); to == 0 {
		return 0, 0, false
	}
	return from, to, true
}

func seconds(s string) int {
	n := 0
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '.' }) {
		v, _ := strconv.Atoi(p)
		n = n*60 + v
	}
	return n
}

func hms(s int) string {
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
