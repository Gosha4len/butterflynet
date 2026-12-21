package bot

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Кнопки под отправленным файлом: трек можно переслать голосовым, короткое видео кружком.
// Файл бот забирает обратно из Telegram только по нажатию, поэтому у себя ничего не хранит.

const (
	circleMax  = 60       // кружок в Telegram не длиннее минуты
	circleSide = 480      // сторона кружка, Telegram пускает до 640
	getFileMax = 20 << 20 // больше 20 МБ Telegram боту обратно не отдаёт
)

func convertKB(it Item) *Keyboard {
	switch {
	case it.Kind == "audio":
		return &Keyboard{Rows: [][]Button{{btn(T("🎙 Голосовым", "🎙 As voice"), "cv:v")}}}
	case it.Kind == "video" && it.Duration > 0 && it.Duration <= circleMax:
		return &Keyboard{Rows: [][]Button{{btn(T("⭕ Кружком", "⭕ As circle"), "cv:c")}}}
	}
	return nil
}

// voiceArgs: OGG с Opus, моно; только в таком виде Telegram показывает голосовое.
func voiceArgs(in, out string) []string {
	return []string{"-y", "-v", "error", "-i", in, "-vn", "-map_metadata", "-1",
		"-c:a", "libopus", "-b:a", "64k", "-ac", "1", "-ar", "48000", out}
}

// circleArgs: квадрат из середины кадра, не длиннее минуты.
func circleArgs(in, out string) []string {
	side := strconv.Itoa(circleSide)
	return []string{"-y", "-v", "error", "-i", in, "-t", strconv.Itoa(circleMax),
		"-vf", "crop='min(iw,ih)':'min(iw,ih)',scale=" + side + ":" + side + ",setsar=1",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "26", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", out}
}

func (b *Bot) convertButton(ctx context.Context, cq *CallbackQuery, kind string) {
	m := cq.Message
	src, out, method, field := m.Audio, "voice.ogg", "sendVoice", "voice"
	if kind == "c" {
		src, out, method, field = m.Video, "circle.mp4", "sendVideoNote", "video_note"
	}
	if src == nil || src.FileID == "" {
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
	b.setKB(ctx, chat, msg, nil) // кнопка своё сделала; второй раз не нажмут
	err := b.convert(ctx, chat, src, kind, out, method, field)
	if err == nil {
		return
	}
	b.setKB(ctx, chat, msg, convertKB(Item{Kind: map[string]string{"v": "audio", "c": "video"}[kind], Duration: 1}))
	text := T("❌ Не вышло: ", "❌ Did not work: ")
	if strings.Contains(err.Error(), "VOICE_MESSAGES_FORBIDDEN") {
		text += T("у тебя в Конфиденциальности Telegram закрыты голосовые сообщения.",
			"voice messages are closed in your Telegram Privacy settings.")
	} else {
		text += T("Telegram или ffmpeg не справились, попробуй ещё раз.", "Telegram or ffmpeg failed, try again.")
	}
	b.tg.Send(ctx, chat, text, 0, nil)
	log.Printf("convert %s: %v", kind, err)
}

func (b *Bot) convert(ctx context.Context, chat int64, src *TGFile, kind, out, method, field string) error {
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
	out = filepath.Join(dir, out)
	args := voiceArgs(in, out)
	if kind == "c" {
		args = circleArgs(in, out)
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if msg, err := exec.CommandContext(cctx, b.cfg.FFmpeg, args...).CombinedOutput(); err != nil {
		return &ffErr{err, strings.TrimSpace(string(msg))}
	}
	f := map[string]string{"chat_id": itoa(chat)}
	if d := min(src.Duration, circleMax); d > 0 && kind == "c" {
		f["duration"], f["length"] = strconv.Itoa(d), strconv.Itoa(circleSide)
	} else if src.Duration > 0 {
		f["duration"] = strconv.Itoa(src.Duration)
	}
	return b.tg.Upload(ctx, method, f, []FilePart{{field, out}}, nil)
}

type ffErr struct {
	err error
	out string
}

func (e *ffErr) Error() string { return "ffmpeg: " + e.err.Error() + " " + truncRunes(e.out, 300) }

func (b *Bot) setKB(ctx context.Context, chat, msg int64, kb *Keyboard) {
	p := map[string]any{"chat_id": chat, "message_id": msg}
	if kb != nil {
		p["reply_markup"] = kb
	}
	if err := b.tg.Call(ctx, "editMessageReplyMarkup", p, nil); err != nil && !isNotModified(err) {
		log.Printf("reply markup: %v", err)
	}
}
