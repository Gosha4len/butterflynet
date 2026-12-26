package bot

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Копии больших файлов, которые бот отправил. Telegram отдаёт боту обратно только до 20 МБ,
// поэтому для кнопок под файлом побольше нужна своя копия. Маленькие не храним: их отдаст Telegram.
// Имя копии - чат и сообщение, возраст - время файла. Срок выбирает хозяин.

const keepTotal = 5 << 30 // не больше 5 ГБ на всё: сверх этого уходят самые старые

func (b *Bot) keepDir() string { return filepath.Join(filepath.Dir(b.cfg.Work), "keep") }

func (b *Bot) keepFor() time.Duration {
	b.smu.Lock()
	defer b.smu.Unlock()
	if b.settings == nil {
		return 0
	}
	return time.Duration(b.settings.KeepHours) * time.Hour
}

func (b *Bot) keepPath(chat, msg int64) string {
	return filepath.Join(b.keepDir(), fmt.Sprintf("%d_%d", chat, msg))
}

// keep забирает уже отправленный файл из папки задания.
func (b *Bot) keep(chat, msg int64, path string) {
	if msg == 0 || b.keepFor() == 0 || fileSize(path) <= getFileMax {
		return
	}
	dst := b.keepPath(chat, msg)
	err := os.MkdirAll(b.keepDir(), 0o700)
	if err == nil {
		err = os.Rename(path, dst)
	}
	if err == nil {
		now := time.Now() // срок считаем от отправки, а не от даты внутри файла
		err = os.Chtimes(dst, now, now)
	}
	if err != nil {
		log.Printf("keep: %v", err)
		return
	}
	b.sweep()
}

// kept: путь к копии или пусто, если её не было или срок вышел.
func (b *Bot) kept(chat, msg int64) string {
	p := b.keepPath(chat, msg)
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || time.Since(st.ModTime()) > b.keepFor() {
		return ""
	}
	return p
}

// sweep удаляет копии старше срока, а если их больше keepTotal, то и самые старые.
func (b *Bot) sweep() {
	ents, err := os.ReadDir(b.keepDir())
	if err != nil {
		return
	}
	type file struct {
		path string
		at   time.Time
		size int64
	}
	var left []file
	var total int64
	limit := b.keepFor()
	for _, e := range ents {
		st, err := e.Info()
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		p := filepath.Join(b.keepDir(), e.Name())
		if time.Since(st.ModTime()) > limit || limit == 0 {
			os.Remove(p)
			continue
		}
		left = append(left, file{p, st.ModTime(), st.Size()})
		total += st.Size()
	}
	sort.Slice(left, func(i, j int) bool { return left[i].at.Before(left[j].at) })
	for _, f := range left {
		if total <= keepTotal {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

func (b *Bot) sweepLoop(ctx context.Context) {
	for ctx.Err() == nil {
		b.sweep()
		sleepCtx(ctx, 5*time.Minute)
	}
}
