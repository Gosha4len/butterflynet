package bot

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Gosha4len/butterflynet/internal/whole"
)

// Большие файлы. Telegram берёт от бота до 50 МБ, поэтому видео и звук больше этого бот режет
// на части без пережатия: качество то же, каждая часть открывается сама по себе.

const maxParts = 20 // больше частей - уже не чат, а свалка

func partsOf(size, limit int64) int {
	if size <= limit {
		return 1
	}
	full := limit * 9 / 10 // с запасом: резать можно только по ключевым кадрам
	return int((size + full - 1) / full)
}

func sizeOf(f ytFormat, dur float64) int64 {
	switch {
	case f.Size > 0:
		return int64(f.Size)
	case f.SizeAbt > 0:
		return int64(f.SizeAbt)
	}
	return int64(f.TBR * 125 * dur) // кбит/с -> байты
}

// audioSize: звук, который yt-dlp приклеит к видео без звука (лучший m4a, иначе лучший).
func audioSize(formats []ytFormat, dur float64) int64 {
	var m4a, other int64
	for _, f := range formats {
		if f.VCodec != "none" || f.ACodec == "none" {
			continue
		}
		if f.Ext == "m4a" {
			m4a = max(m4a, sizeOf(f, dur))
		} else {
			other = max(other, sizeOf(f, dur))
		}
	}
	if m4a > 0 {
		return m4a
	}
	return other
}

// fitChoices: какие качества показать. Убирает то, что не отправить даже частями, и следит,
// чтобы среди кнопок было качество, которое придёт одним файлом, если такое есть.
func fitChoices(ctx context.Context, all []Choice, limit int64) []Choice {
	var ok []Choice
	for _, c := range all {
		if c.Size <= limit || c.Size <= whole.Max && partsOf(c.Size, limit) <= maxParts {
			ok = append(ok, c)
		}
	}
	if len(ok) == 0 {
		ok = all[len(all)-1:]
	}
	out := append([]Choice(nil), ok[:min(len(ok), maxButtons)]...)
	if len(ok) > maxButtons && out[maxButtons-1].Size > limit {
		for _, c := range ok[maxButtons:] {
			if c.Size <= limit {
				out[maxButtons-1] = c
				break
			}
		}
	}
	for i := range out {
		if mb := float64(out[i].Size) / 1e6; mb >= 1 {
			out[i].Label += fmt.Sprintf(T(ctx, " · %.0f МБ", " · %.0f MB"), mb)
		}
	}
	return out
}

// markParts ставит ножницы на кнопки, где файл придёт частями, и объясняет их.
func markParts(ctx context.Context, pr *Probe, limit int64) {
	big := false
	for i := range pr.Choices {
		if pr.Choices[i].Size > limit {
			pr.Choices[i].Label += " ✂️"
			big = true
		}
	}
	if big {
		pr.Ask = fmt.Sprintf(T(ctx, "Выбери качество.\n✂️ больше %d МБ: Telegram не пускает такое от бота одним файлом, пришлю частями без потери качества.",
			"Pick the quality.\n✂️ over %d MB: Telegram does not take that from a bot as one file, I will send it in parts with no quality loss."), limit>>20)
	}
}

// sendBig отправляет частями всё, что больше лимита. Возвращает остальное и то, что отправить не вышло.
func (b *Bot) sendBig(ctx context.Context, chat, status int64, items []Item, kb *Keyboard) (rest []Item, skipped []string, err error) {
	for _, it := range items {
		size := fileSize(it.Path)
		if size <= b.cfg.Limit {
			rest = append(rest, it)
			continue
		}
		if b.whole != nil && chat > 0 && size <= whole.Max {
			err := b.sendWhole(ctx, chat, status, it, kb)
			if err == nil {
				continue
			}
			if ctx.Err() != nil {
				return nil, skipped, ctx.Err()
			}
			log.Printf("whole file: %v", err) // не вышло целиком - пришлём частями
		}
		name := truncRunes(it.Title, 60)
		if partsOf(size, b.cfg.Limit) > maxParts {
			skipped = append(skipped, fmt.Sprintf(T(ctx, "%s: %.0f МБ, это слишком много даже частями. Кинь ссылку ещё раз и выбери качество ниже.",
				"%s: %.0f MB, too much even in parts. Send the link again and pick a lower quality."), name, float64(size)/1e6))
			continue
		}
		b.tg.Edit(ctx, chat, status, T(ctx, "✂️ Режу на части…", "✂️ Cutting into parts…"), kb)
		parts, cutErr := b.split(ctx, it)
		if cutErr != nil {
			if ctx.Err() != nil {
				return nil, skipped, ctx.Err()
			}
			log.Printf("split: %v", cutErr)
			skipped = append(skipped, fmt.Sprintf(T(ctx, "%s: %.0f МБ, а разрезать на части не вышло. Кинь ссылку ещё раз и выбери качество ниже.",
				"%s: %.0f MB, and I could not cut it into parts. Send the link again and pick a lower quality."), name, float64(size)/1e6))
			continue
		}
		for i, p := range parts {
			b.tg.Edit(ctx, chat, status, fmt.Sprintf(T(ctx, "📤 Отправляю часть %d из %d…", "📤 Sending part %d of %d…"), i+1, len(parts)), kb)
			if err := b.sendOne(ctx, chat, p); err != nil {
				return nil, skipped, err
			}
			os.Remove(p.Path)
		}
	}
	return rest, skipped, nil
}

type wholeSender interface {
	Send(ctx context.Context, user int64, f whole.File, kb [][]whole.Button, progress func(done, total int64)) (int64, error)
}

// oneFile: сколько байт бот отдаст одним файлом.
func (b *Bot) oneFile() int64 {
	if b.whole != nil {
		return max(b.cfg.Limit, whole.Max)
	}
	return b.cfg.Limit
}

func (b *Bot) sendWhole(ctx context.Context, chat, status int64, it Item, kb *Keyboard) error {
	f := whole.File{Path: it.Path, Kind: it.Kind, Thumb: it.Thumb, Caption: truncRunes(it.Caption, 1000),
		Duration: it.Duration, Width: it.Width, Height: it.Height}
	var under [][]whole.Button
	switch it.Kind {
	case "audio":
		f.Title, f.Performer = truncRunes(it.Title, 64), truncRunes(it.Performer, 64)
	case "video":
	default:
		f.Kind = "file"
	}
	if k := b.sentKB(ctx, it); k != nil && f.Kind != "file" {
		for _, r := range k.Rows {
			var row []whole.Button
			for _, x := range r {
				row = append(row, whole.Button{Text: x.Text, Data: x.Data})
			}
			under = append(under, row)
		}
	}
	say := func(pct int64) {
		b.tg.Edit(ctx, chat, status, fmt.Sprintf(T(ctx, "📤 Отправляю одним файлом: %d%%", "📤 Sending as one file: %d%%"), pct), kb)
	}
	say(0)
	// куски уходят по нескольку сразу, а ход показываем не чаще раза в 4 секунды и не тормозим отправку
	var done, total atomic.Int64
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(4 * time.Second)
		defer tick.Stop()
		last := int64(0)
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				if t := total.Load(); t > 0 {
					if pct := min(done.Load()*100/t, 99); pct > last {
						last = pct
						say(pct)
					}
				}
			}
		}
	}()
	msg, err := b.whole.Send(ctx, chat, f, under, func(d, t int64) { done.Store(d); total.Store(t) })
	close(stop)
	<-stopped
	if err != nil {
		return err
	}
	if f.Kind != "file" {
		b.keep(chat, msg, it.Path)
	}
	return nil
}

// split режет файл на части не больше лимита, не пережимая. Картинка местами «тяжелее», поэтому делить
// поровну по времени нельзя: сначала режем мелко и смотрим, сколько весит каждый кусочек, потом складываем
// из них части, почти полные, и режем уже по ним.
func (b *Bot) split(ctx context.Context, it Item) ([]Item, error) {
	dur, err := b.length(ctx, it)
	if err != nil {
		return nil, err
	}
	step := dur / float64(partsOf(fileSize(it.Path), b.cfg.Limit)*15)
	dir, small, err := b.segments(ctx, it, "-segment_time", strconv.FormatFloat(step, 'f', 3, 64))
	os.RemoveAll(dir)
	if err != nil {
		return nil, err
	}
	for _, percent := range []int64{97, 90, 80} { // не влезло из-за служебных данных - берём с запасом
		dir, segs, err := b.segments(ctx, it, "-segment_times", cutTimes(small, b.cfg.Limit*percent/100))
		if err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
		fits := true
		for _, s := range segs {
			fits = fits && s.size <= b.cfg.Limit
		}
		if fits && len(segs) > 1 {
			return partItems(ctx, it, segs)
		}
		os.RemoveAll(dir)
	}
	return nil, errors.New("parts do not fit")
}

type segment struct {
	path       string
	start, end float64
	size       int64
}

// cutTimes: где резать, чтобы каждая часть была как можно полнее, но не больше target.
func cutTimes(small []segment, target int64) string {
	var at []string
	var sum int64
	for i, s := range small {
		if i > 0 && sum+s.size > target {
			at = append(at, strconv.FormatFloat(s.start-0.005, 'f', 3, 64)) // чуть раньше ключевого кадра, чтобы попасть в него
			sum = 0
		}
		sum += s.size
	}
	return strings.Join(at, ",")
}

// length: точная длина нужна, чтобы поделить поровну; сайт иногда её не говорит.
func (b *Bot) length(ctx context.Context, it Item) (float64, error) {
	if it.Duration > 0 {
		return float64(it.Duration), nil
	}
	// без файла на выходе ffmpeg ругается, но длину печатает
	out, _ := exec.CommandContext(ctx, b.cfg.FFmpeg, "-hide_banner", "-i", it.Path).CombinedOutput()
	if m := durationRe.FindSubmatch(out); m != nil {
		if d := num(string(m[1]))*3600 + num(string(m[2]))*60 + num(string(m[3])); d > 0 {
			return d, nil
		}
	}
	return 0, errors.New("unknown duration")
}

var durationRe = regexp.MustCompile(`Duration: (\d+):(\d+):(\d+(?:\.\d+)?)`)

// segments режет файл в новую папку рядом с ним. Папку удаляет тот, кто вызвал.
func (b *Bot) segments(ctx context.Context, it Item, how ...string) (string, []segment, error) {
	dir, err := os.MkdirTemp(filepath.Dir(it.Path), ".parts")
	if err != nil {
		return "", nil, err
	}
	ext := strings.ToLower(filepath.Ext(it.Path))
	list := filepath.Join(dir, "list.csv")
	args := []string{"-v", "error", "-y", "-i", it.Path}
	if audioExt[strings.TrimPrefix(ext, ".")] { // у песни обложка лежит отдельной дорожкой, её не режем
		args = append(args, "-map", "0:a:0")
	} else {
		args = append(args, "-map", "0:v:0", "-map", "0:a:0?")
	}
	args = append(args, "-c", "copy", "-f", "segment")
	args = append(append(args, how...), "-reset_timestamps", "1", "-segment_list", list, "-segment_list_type", "csv")
	if ext == ".mp4" || ext == ".m4a" || ext == ".mov" {
		args = append(args, "-segment_format_options", "movflags=+faststart")
	}
	if err := b.ffmpeg(ctx, append(args, filepath.Join(dir, "%04d"+ext))); err != nil {
		return dir, nil, err
	}
	f, err := os.Open(list)
	if err != nil {
		return dir, nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return dir, nil, err
	}
	var segs []segment
	for _, r := range rows {
		if len(r) < 3 {
			return dir, nil, errors.New("segment list: bad line")
		}
		p := filepath.Join(dir, filepath.Base(r[0]))
		segs = append(segs, segment{p, num(r[1]), num(r[2]), fileSize(p)})
	}
	if len(segs) == 0 {
		return dir, nil, errors.New("segment list is empty")
	}
	return dir, segs, nil
}

func partItems(ctx context.Context, it Item, segs []segment) ([]Item, error) {
	ext := filepath.Ext(it.Path)
	stem := strings.TrimSuffix(filepath.Base(it.Path), ext)
	parts := make([]Item, 0, len(segs))
	for i, s := range segs {
		p := it
		p.Path = filepath.Join(filepath.Dir(s.path), fmt.Sprintf("%s %d%s", stem, i+1, ext))
		if err := os.Rename(s.path, p.Path); err != nil {
			return nil, err
		}
		p.Duration = max(int(s.end-s.start+0.5), 1)
		p.Caption = fmt.Sprintf(T(ctx, "%s\nЧасть %d из %d", "%s\nPart %d of %d"), truncRunes(it.Title, 200), i+1, len(segs))
		if it.Kind == "audio" {
			p.Title = fmt.Sprintf("%s (%d/%d)", truncRunes(it.Title, 50), i+1, len(segs))
		}
		parts = append(parts, p)
	}
	return parts, nil
}
