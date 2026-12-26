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
func convertRows(kind string, duration int, mp3 bool) *Keyboard {
	sound := btn(T("🎵 Достать звук", "🎵 Get the sound"), "cv:m")
	voice := btn(T("🎙 Голосовым", "🎙 As voice"), "cv:v")
	circle := btn(T("⭕ Кружком", "⭕ As circle"), "cv:c")
	if duration > circleMax {
		circle.Text = T("⭕ Кружком (первая минута)", "⭕ As circle (first minute)")
	}
	toMP3 := btn(T("🎵 В MP3", "🎵 To MP3"), "cv:m")
	switch kind {
	case "video":
		return &Keyboard{Rows: [][]Button{{sound}, {circle}}}
	case "note":
		return &Keyboard{Rows: [][]Button{{sound}}}
	case "voice":
		return &Keyboard{Rows: [][]Button{{toMP3}}}
	case "audio":
		if mp3 {
			return &Keyboard{Rows: [][]Button{{voice}}}
		}
		return &Keyboard{Rows: [][]Button{{voice}, {toMP3}}}
	}
	return nil
}

// convertKB: кнопки под файлом, который отправляет бот. Больше 20 МБ обратно не забрать, там кнопок нет.
func convertKB(it Item) *Keyboard {
	if fileSize(it.Path) > getFileMax {
		return nil
	}
	return convertRows(it.Kind, it.Duration, strings.EqualFold(filepath.Ext(it.Path), ".mp3"))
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
		b.tg.Send(ctx, m.Chat.ID, fmt.Sprintf(T("❌ Файл %.0f МБ, а Telegram отдаёт боту только до 20 МБ. Пришли покороче или в качестве пониже.",
			"❌ The file is %.0f MB, but Telegram gives bots only up to 20 MB. Send a shorter one or a lower quality."),
			float64(f.FileSize)/(1<<20)), m.MessageID, nil)
		return
	}
	b.tg.Send(ctx, m.Chat.ID, T("Что сделать с файлом?", "What do we do with the file?"), m.MessageID,
		convertRows(kind, f.Duration, isMP3(f)))
}

func inputArgs(in string) []string {
	return []string{"-y", "-v", "error", "-nostdin", "-protocol_whitelist", "file", "-format_whitelist", inputFormats, "-i", in}
}

// voiceArgs: OGG с Opus, моно; только в таком виде Telegram показывает голосовое.
func voiceArgs(in, out string) []string {
	return append(inputArgs(in), "-map", "0:a:0", "-map_metadata", "-1",
		"-c:a", "libopus", "-b:a", "64k", "-ac", "1", "-ar", "48000", out)
}

// circleArgs: квадрат из середины кадра, не длиннее минуты.
func circleArgs(in, out string) []string {
	side := strconv.Itoa(circleSide)
	return append(inputArgs(in), "-t", strconv.Itoa(circleMax),
		"-vf", "crop='min(iw,ih)':'min(iw,ih)',scale="+side+":"+side+",setsar=1",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", out)
}

func mp3Args(in, out string, kbps int) []string {
	return append(inputArgs(in), "-map", "0:a:0", "-map_metadata", "-1",
		"-c:a", "libmp3lame", "-b:a", strconv.Itoa(kbps)+"k", out)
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
	if src == nil || (kind == "c" && what != "video") || !strings.Contains("vcm", kind) || len(kind) != 1 {
		b.tg.Answer(ctx, cq.ID, T("Файла тут уже нет", "The file is gone"), true)
		return
	}
	if src.FileSize > getFileMax {
		b.tg.Answer(ctx, cq.ID, T("Файл больше 20 МБ: Telegram не отдаёт боту такие обратно.",
			"The file is over 20 MB: Telegram does not give such files back to bots."), true)
		return
	}
	b.tg.Answer(ctx, cq.ID, T("Делаю…", "Working…"), false)
	chat, msg := m.Chat.ID, m.MessageID
	left := dropButton(m.Markup, "cv:"+kind) // нажатую кнопку убираем, чтобы не нажали второй раз
	b.setKB(ctx, chat, msg, left)
	err := b.convert(ctx, chat, src, kind)
	if err == nil {
		if panel && left == nil {
			b.tg.Delete(ctx, chat, msg) // сделали всё, что можно: вопрос больше не нужен
		}
		return
	}
	log.Printf("convert %s: %v", kind, err)
	text := T("❌ Не вышло: ", "❌ Did not work: ")
	switch {
	case errors.Is(err, errNoSound):
		b.tg.Send(ctx, chat, T("❌ В этом файле нет звука.", "❌ There is no sound in this file."), 0, nil)
		return // повторять незачем, кнопку не возвращаем
	case errors.Is(err, errTooBig), isTooLarge(err):
		text += T("получилось больше, чем пускает Telegram.", "the result is larger than Telegram allows.")
	case strings.Contains(err.Error(), "VOICE_MESSAGES_FORBIDDEN"):
		text += T("у тебя в Конфиденциальности Telegram закрыты голосовые сообщения.",
			"voice messages are closed in your Telegram Privacy settings.")
	default:
		text += T("Telegram или ffmpeg не справились, попробуй ещё раз.", "Telegram or ffmpeg failed, try again.")
	}
	b.setKB(ctx, chat, msg, m.Markup)
	b.tg.Send(ctx, chat, text, 0, nil)
}

func (b *Bot) convert(ctx context.Context, chat int64, src *TGFile, kind string) error {
	select { // общая очередь с закачками, чтобы не завалить компьютер
	case b.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-b.sem }()
	data, err := b.tg.GetFile(ctx, src.FileID, getFileMax)
	if err != nil {
		return err
	}
	dir := filepath.Join(b.cfg.Work, randHex(8))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return err
	}
	f := map[string]string{"chat_id": itoa(chat)}
	switch kind {
	case "m":
		title := soundTitle(src)
		out := filepath.Join(dir, safeName(truncRunes(title, 60))+".mp3")
		if err := b.ffmpeg(ctx, mp3Args(in, out, mp3Rate(src.Duration, b.cfg.Limit))); err != nil {
			return err
		}
		if fileSize(out) > b.cfg.Limit {
			return errTooBig
		}
		return b.sendOne(ctx, chat, Item{Path: out, Kind: "audio", Title: title, Performer: src.Performer, Duration: src.Duration})
	case "c":
		out := filepath.Join(dir, "circle.mp4")
		if err := b.ffmpeg(ctx, circleArgs(in, out)); err != nil {
			return err
		}
		f["length"] = strconv.Itoa(circleSide)
		if d := min(src.Duration, circleMax); d > 0 {
			f["duration"] = strconv.Itoa(d)
		}
		return b.tg.Upload(ctx, "sendVideoNote", f, []FilePart{{"video_note", out}}, nil)
	default:
		out := filepath.Join(dir, "voice.ogg")
		if err := b.ffmpeg(ctx, voiceArgs(in, out)); err != nil {
			return err
		}
		if src.Duration > 0 {
			f["duration"] = strconv.Itoa(src.Duration)
		}
		return b.tg.Upload(ctx, "sendVoice", f, []FilePart{{"voice", out}}, nil)
	}
}

// soundTitle: как назвать MP3: тег, имя файла или просто «Звук».
func soundTitle(f *TGFile) string {
	if f.Title != "" {
		return f.Title
	}
	if n := strings.TrimSpace(strings.TrimSuffix(f.FileName, filepath.Ext(f.FileName))); n != "" {
		return n
	}
	return T("Звук", "Sound")
}

func (b *Bot) ffmpeg(ctx context.Context, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, b.cfg.FFmpeg, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	s := strings.TrimSpace(string(out))
	if strings.Contains(s, "matches no streams") {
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
