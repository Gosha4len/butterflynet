// Package bot is the butterflyNET Telegram bot: send a link, pick the quality with a button, get the file.
//
// Only the standard library and the official yt-dlp, deno and ffmpeg programs.
// The bot answers only its owner and the people the owner allowed; it ignores everyone else.
// The owner changes the bot from Telegram itself: /settings.
package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
	"github.com/Gosha4len/butterflynet/internal/tools"
)

const (
	DefaultAPI = "https://api.telegram.org"
	pendingTTL = time.Hour
)

var urlRe = regexp.MustCompile(`https?://[^\s<>"']+`)

// Config is what the download code needs; it is built from the layout and the settings.
type Config struct {
	APIURL     string
	Limit      int64 // the Telegram limit for a file sent by a bot, bytes
	MaxP       int
	Aria2      bool
	Aria2Conn  string
	MaxJobs    int
	MaxItems   int
	SpotifyMax int
	FFmpeg     string
	YtDlp      string
	Work       string
}

type pending struct {
	at    time.Time
	probe *Probe
}

type Bot struct {
	cfg     *Config
	tg      *TG
	layout  config.Layout
	sem     chan struct{}
	mu      sync.Mutex
	pending map[string]pending

	smu      sync.Mutex
	settings *config.Settings
	wait     map[int64]string // the owner is expected to send: name | desc | photo
}

// FindFFmpeg: the one the installer chose, then the downloaded one, then the system one.
func FindFFmpeg(l config.Layout) string {
	if p := tools.Load(l).FFmpegPath; fileExists(p) {
		return p
	}
	if p := l.Tool("ffmpeg"); fileExists(p) {
		return p
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return "ffmpeg"
}

// autoUpdate checks yt-dlp and deno once a day and updates them when a new release is out:
// sites change often and an old yt-dlp stops downloading.
func (b *Bot) autoUpdate(ctx context.Context) {
	sleepCtx(ctx, 2*time.Minute)
	for ctx.Err() == nil {
		if time.Since(time.Unix(tools.Load(b.layout).CheckedAt, 0)) > 20*time.Hour {
			b.sem <- struct{}{} // not in the middle of a download
			changed, err := tools.UpdateQuick(ctx, b.layout)
			<-b.sem
			switch {
			case err != nil:
				log.Printf("tools update: %v", err)
			case changed:
				if p := tools.Load(b.layout).YtDlpExe; fileExists(p) {
					b.cfg.YtDlp = p
				}
				log.Printf("tools updated: yt-dlp %s, deno %s", tools.Load(b.layout).YtDlp, tools.Load(b.layout).Deno)
			}
		}
		sleepCtx(ctx, time.Hour)
	}
}

// Run starts the bot and returns when ctx ends.
func Run(ctx context.Context, l config.Layout) error {
	s, err := config.LoadSettings(l.SettingsFile())
	if err != nil {
		return fmt.Errorf("settings: %w (run the installer first)", err)
	}
	if s.Owner == 0 {
		return errors.New("settings: no owner, run the installer again")
	}
	token, err := config.ReadToken(l.TokenFile())
	if err != nil {
		return fmt.Errorf("token: %w", err)
	}
	SetLang(s.Lang)
	api := s.BotAPIURL
	if api == "" {
		api = DefaultAPI
	}
	cfg := &Config{
		APIURL: api, MaxP: s.MaxP, MaxJobs: s.MaxJobs, MaxItems: s.MaxItems, SpotifyMax: s.SpotifyMax,
		FFmpeg: FindFFmpeg(l), YtDlp: tools.Load(l).YtDlpExe, Work: filepath.Join(l.Cache, "jobs"),
		Limit: 50 << 20, Aria2Conn: "8",
	}
	if !fileExists(cfg.YtDlp) {
		return errors.New("yt-dlp is not installed, run the installer again")
	}
	// yt-dlp finds deno through PATH
	os.Setenv("PATH", l.Bin()+string(os.PathListSeparator)+os.Getenv("PATH"))
	if api != DefaultAPI { // own Telegram Bot API server: up to 2 GB
		cfg.Limit = 2000 << 20
	}
	if _, err := exec.LookPath("aria2c"); err == nil {
		cfg.Aria2 = true
	}
	if err := os.RemoveAll(cfg.Work); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.Work, 0o700); err != nil {
		return err
	}
	b := &Bot{cfg: cfg, tg: NewTG(api, token), layout: l, sem: make(chan struct{}, cfg.MaxJobs),
		pending: map[string]pending{}, settings: s, wait: map[int64]string{}}
	b.setCommands(ctx)
	go b.autoUpdate(ctx)
	log.Printf("butterflyNET started: access %s, %d in the list, limit %d MB, yt-dlp %s", s.Access, len(s.People), cfg.Limit>>20, cfg.YtDlp)
	b.run(ctx)
	log.Print("stopped")
	return nil
}

func (b *Bot) run(ctx context.Context) {
	var offset int64
	for ctx.Err() == nil {
		var ups []Update
		err := b.tg.Call(ctx, "getUpdates", map[string]any{
			"offset": offset, "timeout": 50, "allowed_updates": []string{"message", "callback_query"},
		}, &ups)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("getUpdates: %v", err)
				sleepCtx(ctx, 5*time.Second)
			}
			continue
		}
		for _, u := range ups {
			offset = u.UpdateID + 1
			go b.handle(ctx, u)
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func (b *Bot) can(id int64) bool {
	b.smu.Lock()
	defer b.smu.Unlock()
	return b.settings.Can(id)
}

func (b *Bot) isOwner(id int64) bool {
	b.smu.Lock()
	defer b.smu.Unlock()
	return id != 0 && id == b.settings.Owner
}

func (b *Bot) handle(ctx context.Context, u Update) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic in a handler: %v", r)
		}
	}()
	switch {
	case u.Message != nil && u.Message.From != nil && b.can(u.Message.From.ID):
		b.handleMessage(ctx, u.Message)
	case u.CallbackQuery != nil && b.can(u.CallbackQuery.From.ID):
		b.handleCallback(ctx, u.CallbackQuery)
	}
}

func helpText() string {
	return T("Кидай ссылку: YouTube, Instagram, TikTok, VK Видео, Twitch, X (Twitter), Pinterest, SoundCloud, Spotify, Яндекс Музыка.\n"+
		"Сайта нет в списке? Всё равно кидай: я качаю через yt-dlp, а он знает больше тысячи сайтов.\n"+
		"Я покажу кнопки качества, выбираешь, и я присылаю файл.\n\n"+
		"Звук: MP3 320 или оригинал без пережатия (лучше источника не бывает).\n"+
		"Музыка: ссылки Spotify, Apple Music, Deezer, Шазама, Яндекс Музыки. Нахожу этот трек на YouTube или SoundCloud и присылаю MP3 320 с обложкой.\n"+
		"Можно просто написать название: Скриптонит - Положение.",
		"Send a link: YouTube, Instagram, TikTok, VK Video, Twitch, X (Twitter), Pinterest, SoundCloud, Spotify, Yandex Music.\n"+
			"The site is not in the list? Send it anyway: I download through yt-dlp, and it knows over a thousand sites.\n"+
			"I show quality buttons, you pick one, I send the file.\n\n"+
			"Audio: MP3 320 or the original without re-encoding (nothing beats the source).\n"+
			"Music: Spotify, Apple Music, Deezer, Shazam, Yandex Music links. I find the track on YouTube or SoundCloud and send an MP3 320 with the cover.\n"+
			"Or just write the name: Imagine Dragons - Believer.")
}

func (b *Bot) handleMessage(ctx context.Context, m *Message) {
	b.dropOld()
	if b.isOwner(m.From.ID) && b.settingsInput(ctx, m) {
		return
	}
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	switch {
	case strings.HasPrefix(text, "/start"), strings.HasPrefix(text, "/help"):
		help := helpText()
		if b.isOwner(m.From.ID) {
			help += T("\n\nНастройки бота: /settings", "\n\nBot settings: /settings")
		}
		b.tg.Send(ctx, m.Chat.ID, escape(help), 0, nil)
		return
	case strings.HasPrefix(text, "/settings"):
		if b.isOwner(m.From.ID) {
			b.showSettings(ctx, m.Chat.ID, 0)
		}
		return
	}
	link := urlRe.FindString(text)
	if link == "" {
		// no link: a track name, like "Artist - Title"
		t, ok := textQuery(text)
		if !ok {
			b.tg.Send(ctx, m.Chat.ID, T("Кинь ссылку или название трека 🙂", "Send a link or a track name 🙂"), m.MessageID, nil)
			return
		}
		status, err := b.tg.Send(ctx, m.Chat.ID, T("🔍 Ищу трек…", "🔍 Looking for the track…"), m.MessageID, nil)
		if err != nil {
			return
		}
		pr, _ := musicProbe("", "", []spTrack{t})
		b.runJob(ctx, m.Chat.ID, status, pr, pr.Choices[0])
		return
	}
	status, err := b.tg.Send(ctx, m.Chat.ID, T("🔍 Смотрю ссылку…", "🔍 Looking at the link…"), m.MessageID, nil)
	if err != nil {
		log.Printf("sendMessage: %v", err)
		return
	}
	link = unwrap(ctx, link) // a link copied from Yandex or Google search
	var pr *Probe
	if t, ok := shazamFromText(text); ok && musicService(link) == "shazam" {
		t.Page = link // shared from the Shazam app: the title and artist are in the text
		pr, err = musicProbe(link, "", []spTrack{t})
	} else {
		pr, err = b.probe(ctx, link)
	}
	if err != nil {
		b.fail(ctx, m.Chat.ID, status, "probe", err)
		return
	}
	if len(pr.Choices) == 1 && !pr.Confirm {
		b.runJob(ctx, m.Chat.ID, status, pr, pr.Choices[0])
		return
	}
	pid := randHex(4)
	b.mu.Lock()
	b.pending[pid] = pending{time.Now(), pr}
	b.mu.Unlock()
	title := T("Что качаем?", "What do we download?")
	if pr.Title != "" {
		title = escape(truncRunes(pr.Title, 200))
	}
	ask := T("Выбери качество:", "Pick the quality:")
	if pr.Confirm {
		ask = T("Качаем?", "Download?")
	}
	b.tg.Edit(ctx, m.Chat.ID, status, "<b>"+title+"</b>\n"+ask, keyboard(pid, pr))
}

func escape(s string) string { return html.EscapeString(s) }

func truncRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func keyboard(pid string, pr *Probe) *Keyboard {
	kb := &Keyboard{}
	var row []Button
	for i, c := range pr.Choices {
		row = append(row, Button{Text: c.Label, Data: fmt.Sprintf("dl:%s:%d", pid, i)})
		if len(row) == 2 {
			kb.Rows = append(kb.Rows, row)
			row = nil
		}
	}
	if row != nil {
		kb.Rows = append(kb.Rows, row)
	}
	kb.Rows = append(kb.Rows, []Button{{Text: T("✖️ Отмена", "✖️ Cancel"), Data: "x:" + pid}})
	return kb
}

func (b *Bot) dropOld() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, p := range b.pending {
		if time.Since(p.at) > pendingTTL {
			delete(b.pending, k)
		}
	}
}

func (b *Bot) takePending(pid string) *Probe {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.pending[pid]
	if !ok {
		return nil
	}
	delete(b.pending, pid)
	return p.probe
}

func (b *Bot) handleCallback(ctx context.Context, cq *CallbackQuery) {
	parts := strings.Split(cq.Data, ":")
	if cq.Message == nil || len(parts) < 2 {
		b.tg.Answer(ctx, cq.ID, "", false)
		return
	}
	chat, msg := cq.Message.Chat.ID, cq.Message.MessageID
	switch parts[0] {
	case "x":
		b.takePending(parts[1])
		b.tg.Answer(ctx, cq.ID, T("Отменил", "Cancelled"), false)
		b.tg.Delete(ctx, chat, msg)
	case "dl":
		pr := b.takePending(parts[1])
		idx := -1
		if len(parts) == 3 {
			idx, _ = strconv.Atoi(parts[2])
		}
		if pr == nil || idx < 0 || idx >= len(pr.Choices) {
			b.tg.Answer(ctx, cq.ID, T("Кнопки устарели, кинь ссылку ещё раз", "These buttons are old, send the link again"), true)
			return
		}
		b.tg.Answer(ctx, cq.ID, "", false)
		b.runJob(ctx, chat, msg, pr, pr.Choices[idx])
	case "set":
		if b.isOwner(cq.From.ID) {
			b.settingsButton(ctx, cq, parts[1:])
			return
		}
		b.tg.Answer(ctx, cq.ID, "", false)
	default:
		b.tg.Answer(ctx, cq.ID, "", false)
	}
}

func (b *Bot) fail(ctx context.Context, chat, status int64, what string, err error) {
	var f *Failed
	if errors.As(err, &f) {
		b.tg.Edit(ctx, chat, status, "❌ "+escape(f.Msg), nil)
		return
	}
	log.Printf("%s: %v", what, err)
	b.tg.Edit(ctx, chat, status, T("❌ Что-то сломалось (", "❌ Something broke (")+what+").", nil)
}

func (b *Bot) runJob(ctx context.Context, chat, status int64, pr *Probe, ch Choice) {
	label := escape(ch.Label)
	select {
	case b.sem <- struct{}{}:
	default:
		b.tg.Edit(ctx, chat, status, T("⏳ В очереди: ", "⏳ Waiting: ")+label, nil)
		select {
		case b.sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
	}
	defer func() { <-b.sem }()
	b.tg.Edit(ctx, chat, status, T("⏬ Качаю: ", "⏬ Downloading: ")+label, nil)

	dir := filepath.Join(b.cfg.Work, randHex(8))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.fail(ctx, chat, status, "folder", err)
		return
	}
	defer os.RemoveAll(dir)

	if ch.Mode == "spotify" {
		misses := b.spotifyJob(ctx, chat, status, pr, dir)
		switch {
		case len(misses) == 0:
			b.tg.Delete(ctx, chat, status)
		case len(misses) == len(pr.Spotify) && len(misses) == 1:
			var kb *Keyboard
			t := pr.Spotify[0]
			if t.Page != "" && t.Source != "text" {
				kb = &Keyboard{Rows: [][]Button{{{Text: T("▶️ Открыть в ", "▶️ Open in ") + serviceName(t.Source), URL: t.Page}}}}
			}
			b.tg.Edit(ctx, chat, status, T("❌ Не нашёл ни на YouTube, ни на SoundCloud: ", "❌ Not found on YouTube or SoundCloud: ")+escape(misses[0]), kb)
		default:
			b.tg.Edit(ctx, chat, status, T("⚠️ Не нашёл ни на YouTube, ни на SoundCloud:\n", "⚠️ Not found on YouTube or SoundCloud:\n")+escape(strings.Join(misses, "\n")), nil)
		}
		return
	}

	var pmu sync.Mutex
	prog := ""
	tickCtx, stopTick := context.WithCancel(ctx)
	go func() {
		shown := ""
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-tickCtx.Done():
				return
			case <-t.C:
				pmu.Lock()
				p := prog
				pmu.Unlock()
				if p != "" && p != shown {
					shown = p
					b.tg.Edit(tickCtx, chat, status, "⏬ "+label+" · "+escape(p), nil)
				}
			}
		}
	}()
	items, err := b.download(ctx, pr, ch, dir, func(s string) {
		pmu.Lock()
		prog = s
		pmu.Unlock()
	})
	stopTick()
	if err != nil {
		b.fail(ctx, chat, status, "download", err)
		return
	}
	b.tg.Edit(ctx, chat, status, T("📤 Отправляю…", "📤 Sending…"), nil)
	skipped, err := b.sendItems(ctx, chat, items)
	if err != nil {
		b.fail(ctx, chat, status, "send", err)
		return
	}
	if len(skipped) > 0 {
		b.tg.Edit(ctx, chat, status, "⚠️ "+escape(strings.Join(skipped, "\n")), nil)
		return
	}
	b.tg.Delete(ctx, chat, status)
}
