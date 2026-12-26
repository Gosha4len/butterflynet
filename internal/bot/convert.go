package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Переделка файлов по кнопке: звук из видео в MP3, аудио в голосовое, видео в кружок.
// Работает и с тем, что прислал бот, и с файлом, который прислал человек.
// Файл бот забирает из Telegram только по нажатию, поэтому у себя ничего не хранит.

const (
	circleMax  = 60       // кружок в Telegram не длиннее минуты
	circleSide = 480      // сторона кружка, Telegram пускает до 640
	getFileMax = 20 << 20 // больше 20 МБ Telegram боту не отдаёт
)

// Файл мог прислать кто угодно, поэтому ffmpeg открывает только обычные аудио и видео.
// Без этого списка плейлист под видом видео мог бы заставить его читать чужие файлы или ходить в сеть.
const inputFormats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,asf,flv,mpeg,mpegts," +
	"mp3,ogg,wav,w64,flac,aac,amr,aiff,caf,ape,wv"

var (
	errNoSound = errors.New("no sound in the file")
	errEmpty   = errors.New("nothing was written")
	errTooBig  = errors.New("the result is over the Telegram limit")
)

// mediaOf: файл из сообщения и его вид: video, audio, voice, note. nil, если переделывать нечего.
func mediaOf(m *Message) (*TGFile, string) {
	if m == nil {
		return nil, ""
	}
	f, kind := m.Video, "video"
	switch {
	case m.Video != nil:
	case m.Audio != nil:
		f, kind = m.Audio, "audio"
	case m.Voice != nil:
		f, kind = m.Voice, "voice"
	case m.VideoNote != nil:
		f, kind = m.VideoNote, "note"
	case m.Animation != nil:
		f, kind = m.Animation, "gif"
	case m.Document != nil:
		f, kind = m.Document, docKind(m.Document)
	}
	if f == nil || f.FileID == "" || kind == "" {
		return nil, ""
	}
	return f, kind
}

func docKind(f *TGFile) string {
	switch {
	case strings.HasPrefix(f.MimeType, "video/"):
		return "video"
	case strings.HasPrefix(f.MimeType, "audio/"):
		return "audio"
	}
	switch strings.ToLower(filepath.Ext(f.FileName)) {
	case ".mp4", ".mov", ".mkv", ".webm", ".avi", ".m4v", ".3gp":
		return "video"
	case ".mp3", ".m4a", ".ogg", ".opus", ".wav", ".flac", ".aac", ".aiff":
		return "audio"
	}
	return ""
}

func isMP3(f *TGFile) bool {
	return f.MimeType == "audio/mpeg" || f.MimeType == "audio/mp3" || strings.EqualFold(filepath.Ext(f.FileName), ".mp3")
}

// convertRows: что можно сделать с файлом такого вида.
func convertRows(ctx context.Context, kind string, duration int, mp3 bool) *Keyboard {
	sound := btn(T(ctx, "🎵 Достать звук", "🎵 Get the sound"), "cv:m")
	voice := btn(T(ctx, "🎙 Голосовым", "🎙 As voice"), "cv:v")
	circle := btn(T(ctx, "⭕ Кружком", "⭕ As circle"), "cv:c")
	if duration > circleMax {
		circle.Text = T(ctx, "⭕ Кружком (1-я минута)", "⭕ As circle (first minute)")
	}
	cut := btn(T(ctx, "✂️ Обрезать", "✂️ Cut"), "cv:t")
	toMP3 := btn(T(ctx, "🎵 В MP3", "🎵 To MP3"), "cv:m")
	switch kind {
	case "video":
		return &Keyboard{Rows: [][]Button{{sound, cut}, {circle, btn(T(ctx, "🎞 Гифкой", "🎞 As GIF"), "cv:g")}}}
	case "gif":
		return &Keyboard{Rows: [][]Button{{circle, cut}}}
	case "note":
		return &Keyboard{Rows: [][]Button{{sound}}}
	case "voice":
		return &Keyboard{Rows: [][]Button{{toMP3}}}
	case "audio":
		kb := &Keyboard{Rows: [][]Button{{voice, cut}, {btn(T(ctx, "✏️ Название и обложка", "✏️ Title and cover"), "cv:e")}}}
		if !mp3 {
			kb.Rows = append(kb.Rows, []Button{toMP3})
		}
		return kb
	}
	return nil
}

// sentKB: кнопки под файлом, который отправляет бот. Больше 20 МБ Telegram обратно не отдаст,
// там кнопки есть, только если бот хранит свою копию.
func (b *Bot) sentKB(ctx context.Context, it Item) *Keyboard {
	if fileSize(it.Path) > getFileMax && b.keepFor() == 0 {
		return nil
	}
	return convertKB(ctx, it)
}

func convertKB(ctx context.Context, it Item) *Keyboard {
	return convertRows(ctx, it.Kind, it.Duration, strings.EqualFold(filepath.Ext(it.Path), ".mp3"))
}

// dropButton: клавиатура без нажатой кнопки; nil, если больше ничего не осталось.
func dropButton(kb *Keyboard, data string) *Keyboard {
	if kb == nil {
		return nil
	}
	out := &Keyboard{}
	for _, row := range kb.Rows {
		var left []Button
		for _, x := range row {
			if x.Data != data {
				left = append(left, x)
			}
		}
		if left != nil {
			out.Rows = append(out.Rows, left)
		}
	}
	if out.Rows == nil {
		return nil
	}
	return out
}

// offerFile: человек прислал свой файл, показываем, что с ним можно сделать.
func (b *Bot) offerFile(ctx context.Context, m *Message, f *TGFile, kind string) {
	if f.FileSize > getFileMax {
		b.tg.Send(ctx, m.Chat.ID, fmt.Sprintf(T(ctx, "❌ Файл %.0f МБ, а Telegram отдаёт боту только до 20 МБ. Пришли покороче или в качестве пониже.",
			"❌ The file is %.0f MB, but Telegram gives bots only up to 20 MB. Send a shorter one or a lower quality."),
			float64(f.FileSize)/(1<<20)), m.MessageID, nil)
		return
	}
	b.tg.Send(ctx, m.Chat.ID, T(ctx, "Что сделать с файлом?", "What do we do with the file?"), m.MessageID,
		convertRows(ctx, kind, f.Duration, isMP3(f)))
}

// inputArgs открывает файл; from и to в секундах, нули значат «с начала» и «до конца».
func inputArgs(in string, from, to int) []string {
	a := []string{"-y", "-v", "error", "-nostdin"}
	if from > 0 {
		a = append(a, "-ss", strconv.Itoa(from))
	}
	if to > from {
		a = append(a, "-t", strconv.Itoa(to-from))
	}
	return append(a, "-protocol_whitelist", "file", "-format_whitelist", inputFormats, "-i", in)
}

const evenSize = "scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1"

func cutVideoArgs(in, out string, from, to int) []string {
	return append(inputArgs(in, from, to), "-map", "0:v:0", "-map", "0:a:0?", "-vf", evenSize,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart", out)
}

// gifArgs: гифка в Telegram это MP4 без звука, она легче и чётче настоящей .gif.
func gifArgs(in, out string, from, to int) []string {
	return append(inputArgs(in, from, to), "-map", "0:v:0", "-an",
		"-vf", "scale='trunc(min(720,iw)/2)*2':-2,setsar=1,fps='min(30,source_fps)'",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "25", "-pix_fmt", "yuv420p", "-movflags", "+faststart", out)
}

// coverArgs достаёт обложку из трека (или приводит присланную картинку к обычному JPEG).
func coverArgs(input []string, out string) []string {
	return append(input, "-map", "0:v:0", "-frames:v", "1", "-vf", "scale='min(1000,iw)':-2", "-q:v", "3", "-c:v", "mjpeg", "-f", "image2", "-update", "1", out)
}

// trackArgs собирает MP3: звук (без пережатия, если он уже MP3), подпись и обложка.
func trackArgs(in, cover, out string, from, to, kbps int, mp3 bool, title, artist string) []string {
	a := inputArgs(in, from, to)
	if cover != "" {
		a = append(a, "-f", "jpeg_pipe", "-i", cover)
	}
	a = append(a, "-map", "0:a:0")
	if cover != "" {
		a = append(a, "-map", "1:v:0", "-c:v", "copy", "-disposition:v", "attached_pic",
			"-metadata:s:v", "title=Album cover", "-metadata:s:v", "comment=Cover (front)")
	}
	if mp3 {
		a = append(a, "-c:a", "copy")
	} else {
		a = append(a, "-c:a", "libmp3lame", "-b:a", strconv.Itoa(kbps)+"k")
	}
	a = append(a, "-id3v2_version", "3", "-metadata", "title="+title)
	if artist != "" {
		a = append(a, "-metadata", "artist="+artist)
	}
	return append(a, out)
}

// voiceArgs: OGG с Opus, моно; только в таком виде Telegram показывает голосовое.
func voiceArgs(in, out string) []string {
	return append(inputArgs(in, 0, 0), "-map", "0:a:0", "-map_metadata", "-1",
		"-c:a", "libopus", "-b:a", "64k", "-ac", "1", "-ar", "48000", out)
}

// circleArgs: квадрат из середины кадра, не длиннее минуты.
func circleArgs(in, out string) []string {
	side := strconv.Itoa(circleSide)
	return append(inputArgs(in, 0, 0), "-t", strconv.Itoa(circleMax),
		"-vf", "crop='min(iw,ih)':'min(iw,ih)',scale="+side+":"+side+",setsar=1",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", out)
}

// mp3Rate: лучшее качество, с которым файл такой длины влезет в limit байт.
func mp3Rate(duration int, limit int64) int {
	if duration <= 0 {
		return 192
	}
	for _, k := range []int{320, 256, 192, 128, 96, 64} {
		if int64(duration)*int64(k)*1000/8 < limit*95/100 {
			return k
		}
	}
	return 32
}

func (b *Bot) convertButton(ctx context.Context, cq *CallbackQuery, kind string) {
	m := cq.Message
	src, what := mediaOf(m)
	panel := false // кнопки под нашим вопросом, а сам файл в сообщении, на которое он отвечает
	if src == nil {
		src, what = mediaOf(m.ReplyTo)
		panel = true
	}
	if src == nil || !canConvert(what, kind) {
		b.tg.Answer(ctx, cq.ID, T(ctx, "Файла тут уже нет", "The file is gone"), true)
		return
	}
	chat, msg := m.Chat.ID, m.MessageID
	if src.FileSize > getFileMax && b.kept(chat, msg) == "" {
		b.tg.Answer(ctx, cq.ID, T(ctx, "Файл больше 20 МБ, и копии на компьютере уже нет. Кинь ссылку ещё раз.",
			"The file is over 20 MB and the copy on the computer is gone. Send the link again."), true)
		return
	}
	src.chat, src.msg = chat, msg      // где искать копию
	if strings.Contains("tge", kind) { // сначала спросить; кнопку не убираем, резать можно много раз
		b.tg.Answer(ctx, cq.ID, "", false)
		b.askEdit(ctx, chat, msg, &edit{src: src, what: what, kind: kind})
		return
	}
	b.tg.Answer(ctx, cq.ID, T(ctx, "Делаю…", "Working…"), false)
	left := dropButton(m.Markup, "cv:"+kind) // нажатую кнопку убираем, чтобы не нажали второй раз
	b.setKB(ctx, chat, msg, left)
	err := b.convert(ctx, chat, src, what, convJob{kind: kind})
	if err == nil {
		if panel && left == nil {
			b.tg.Delete(ctx, chat, msg) // сделали всё, что можно: вопрос больше не нужен
		}
		return
	}
	if !errors.Is(err, errNoSound) { // без звука повторять незачем, кнопку не возвращаем
		b.setKB(ctx, chat, msg, m.Markup)
	}
	b.convertFail(ctx, chat, kind, err)
}

// canConvert: кнопки с таким действием под таким файлом быть может (данные кнопки приходят снаружи).
func canConvert(what, kind string) bool {
	switch kind {
	case "m":
		return what != "gif"
	case "v", "e":
		return what == "audio"
	case "t":
		return what == "video" || what == "audio" || what == "gif"
	case "c":
		return what == "video" || what == "gif"
	case "g":
		return what == "video"
	}
	return false
}

func (b *Bot) convertFail(ctx context.Context, chat int64, kind string, err error) {
	log.Printf("convert %s: %v", kind, err)
	text := T(ctx, "❌ Не вышло: ", "❌ Did not work: ")
	switch {
	case errors.Is(err, errNoSound):
		b.tg.Send(ctx, chat, T(ctx, "❌ В этом файле нет звука.", "❌ There is no sound in this file."), 0, nil)
		return
	case errors.Is(err, errEmpty):
		text += T(ctx, "в этом месте файла ничего нет, проверь время.", "there is nothing at that point of the file, check the time.")
	case errors.Is(err, errTooBig), isTooLarge(err):
		text += T(ctx, "получилось больше, чем пускает Telegram.", "the result is larger than Telegram allows.")
	case strings.Contains(err.Error(), "VOICE_MESSAGES_FORBIDDEN"):
		text += T(ctx, "у тебя в Конфиденциальности Telegram закрыты голосовые сообщения.",
			"voice messages are closed in your Telegram Privacy settings.")
	default:
		text += T(ctx, "Telegram или ffmpeg не справились, попробуй ещё раз.", "Telegram or ffmpeg failed, try again.")
	}
	b.tg.Send(ctx, chat, text, 0, nil)
}

// convJob: что сделать с файлом. from и to в секундах.
type convJob struct {
	kind          string
	from, to      int
	title, artist string
	cover         string // file_id присланной картинки
}

func (b *Bot) convert(ctx context.Context, chat int64, src *TGFile, what string, job convJob) error {
	select { // общая очередь с закачками, чтобы не завалить компьютер
	case b.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-b.sem }()
	dir := filepath.Join(b.cfg.Work, randHex(8))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in")
	if p := b.kept(src.chat, src.msg); src.FileSize > getFileMax && p != "" {
		if err := os.Link(p, in); err != nil { // ссылка: копию могут удалить по сроку прямо во время работы
			in = p
		}
	} else {
		data, err := b.tg.GetFile(ctx, src.FileID, getFileMax)
		if err != nil {
			return err
		}
		if err := os.WriteFile(in, data, 0o600); err != nil {
			return err
		}
	}
	dur := src.Duration
	if job.to > 0 {
		dur = job.to - job.from
	} else if dur > 0 {
		dur -= job.from
	}
	f := map[string]string{"chat_id": itoa(chat)}
	if dur > 0 {
		f["duration"] = strconv.Itoa(dur)
	}
	// run: ffmpeg и проверка, что получилось и влезает
	run := func(args []string) error {
		if err := b.ffmpeg(ctx, args); err != nil {
			return err
		}
		switch n := fileSize(args[len(args)-1]); {
		case n < 1000:
			return errEmpty
		case n > b.cfg.Limit:
			return errTooBig
		}
		return nil
	}
	kind := job.kind
	if kind == "t" && what == "audio" {
		kind = "m" // обрезанное аудио это тот же MP3, только с временем
	}
	switch kind {
	case "m", "e":
		it, err := b.makeTrack(ctx, dir, in, src, what, job, dur, run)
		if err != nil {
			return err
		}
		return b.sendOne(ctx, chat, *it)
	case "t":
		out := filepath.Join(dir, safeName(truncRunes(soundTitle(ctx, src), 60))+".mp4")
		if err := run(cutVideoArgs(in, out, job.from, job.to)); err != nil {
			return err
		}
		return b.sendOne(ctx, chat, Item{Path: out, Kind: "video", Duration: dur, Width: src.Width, Height: src.Height})
	case "g":
		out := filepath.Join(dir, "gif.mp4")
		if err := run(gifArgs(in, out, job.from, job.to)); err != nil {
			return err
		}
		return b.tg.Upload(ctx, "sendAnimation", f, []FilePart{{"animation", out}}, nil)
	case "c":
		out := filepath.Join(dir, "circle.mp4")
		if err := run(circleArgs(in, out)); err != nil {
			return err
		}
		f["length"] = strconv.Itoa(circleSide)
		if dur > circleMax {
			f["duration"] = strconv.Itoa(circleMax)
		}
		return b.tg.Upload(ctx, "sendVideoNote", f, []FilePart{{"video_note", out}}, nil)
	default:
		out := filepath.Join(dir, "voice.ogg")
		if err := run(voiceArgs(in, out)); err != nil {
			return err
		}
		return b.tg.Upload(ctx, "sendVoice", f, []FilePart{{"voice", out}}, nil)
	}
}

// makeTrack: MP3 с подписью и обложкой. Чего человек не менял, остаётся прежним.
func (b *Bot) makeTrack(ctx context.Context, dir, in string, src *TGFile, what string, job convJob, dur int, run func([]string) error) (*Item, error) {
	title, artist := firstNonEmpty(job.title, soundTitle(ctx, src)), firstNonEmpty(job.artist, src.Performer)
	cover := filepath.Join(dir, "cover.jpg")
	if job.cover != "" {
		pic, err := b.tg.GetFile(ctx, job.cover, 10<<20)
		if err != nil {
			return nil, err
		}
		raw := filepath.Join(dir, "raw")
		if err := os.WriteFile(raw, pic, 0o600); err != nil {
			return nil, err
		}
		if err := b.ffmpeg(ctx, coverArgs([]string{"-y", "-v", "error", "-nostdin", "-f", "jpeg_pipe", "-i", raw}, cover)); err != nil {
			return nil, err
		}
	} else if what != "audio" || b.ffmpeg(ctx, coverArgs(inputArgs(in, 0, 0), cover)) != nil || fileSize(cover) == 0 {
		cover = "" // у видео кадр обложкой не делаем, у трека её может не быть
	}
	out := filepath.Join(dir, safeName(truncRunes(strings.TrimPrefix(artist+" - "+title, " - "), 60))+".mp3")
	if err := run(trackArgs(in, cover, out, job.from, job.to, mp3Rate(dur, b.cfg.Limit), what == "audio" && isMP3(src), title, artist)); err != nil {
		return nil, err
	}
	it := &Item{Path: out, Kind: "audio", Title: title, Performer: artist, Duration: dur}
	if cover != "" {
		it.Thumb = tgThumb(b.cfg.FFmpeg, cover)
	}
	return it, nil
}

// soundTitle: как назвать MP3: тег, имя файла или просто «Звук».
func soundTitle(ctx context.Context, f *TGFile) string {
	if f.Title != "" {
		return f.Title
	}
	if n := strings.TrimSpace(strings.TrimSuffix(f.FileName, filepath.Ext(f.FileName))); n != "" {
		return n
	}
	return T(ctx, "Звук", "Sound")
}

func (b *Bot) ffmpeg(ctx context.Context, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, b.cfg.FFmpeg, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	s := strings.TrimSpace(string(out))
	if strings.Contains(s, "0:a:0") && strings.Contains(s, "matches no streams") {
		return errNoSound
	}
	return fmt.Errorf("ffmpeg: %w %s", err, truncRunes(s, 300))
}

func (b *Bot) setKB(ctx context.Context, chat, msg int64, kb *Keyboard) {
	p := map[string]any{"chat_id": chat, "message_id": msg}
	if kb != nil {
		p["reply_markup"] = kb
	}
	if err := b.tg.Call(ctx, "editMessageReplyMarkup", p, nil); err != nil && !isNotModified(err) {
		log.Printf("reply markup: %v", err)
	}
}
