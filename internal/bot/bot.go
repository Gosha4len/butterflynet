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
	"github.com/Gosha4len/butterflynet/internal/whole"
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
	whole   wholeSender // nil, если ключа приложения нет: тогда большие файлы идут частями
	sem     chan struct{}
	mu      sync.Mutex
	pending map[string]pending
	edits   map[int64]*edit // чат, где ждём время, название или обложку

	smu      sync.Mutex
	settings *config.Settings
	wait     map[int64]string // the owner is expected to send: name | desc | photo

	jmu  sync.Mutex
	jobs map[string]context.CancelFunc // идущие скачивания по сообщению с ходом: кнопка «Отмена»

	rmu sync.Mutex
	rel releaseState // the latest butterflyNET release and what the owner has seen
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
		b.checkRelease(ctx)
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
		pending: map[string]pending{}, edits: map[int64]*edit{}, settings: s, wait: map[int64]string{}, jobs: map[string]context.CancelFunc{}}
	if api == DefaultAPI {
		if k, err := config.ReadAppKey(l.KeyFile()); err == nil {
			b.whole = whole.New(k, token, l.State)
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Printf("app key: %v", err)
		}
	}
	b.setCommands(ctx)
	b.loadRelease()
	go b.autoUpdate(ctx)
	go b.sweepLoop(ctx)
	log.Printf("butterflyNET started: access %s, %d in the list, limit %d MB, yt-dlp %s", s.Access, len(s.People), b.oneFile()>>20, cfg.YtDlp)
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
	case u.Message != nil && u.Message.From != nil && b.redeem(ctx, u.Message):
	case u.Message != nil && u.Message.From != nil && (b.can(u.Message.From.ID) || b.known(u.Message.From.ID)) &&
		b.privacyCommand(withLang(ctx, b.langFor(u.Message.From)), u.Message):
	case u.CallbackQuery != nil && strings.HasPrefix(u.CallbackQuery.Data, "fg:") && (b.can(u.CallbackQuery.From.ID) || b.known(u.CallbackQuery.From.ID)):
		b.forgetButton(withLang(ctx, b.langFor(&u.CallbackQuery.From)), u.CallbackQuery)
	case u.Message != nil && u.Message.From != nil && !b.can(u.Message.From.ID):
		b.expired(ctx, u.Message)
	case u.Message != nil && u.Message.From != nil:
		b.handleMessage(withLang(ctx, b.langFor(u.Message.From)), u.Message)
	case u.CallbackQuery != nil && b.can(u.CallbackQuery.From.ID):
		b.handleCallback(withLang(ctx, b.langFor(&u.CallbackQuery.From)), u.CallbackQuery)
	}
}

func helpText(ctx context.Context) string {
	return T(ctx, "Кидай ссылку: YouTube, Instagram, TikTok, VK Видео, Twitch, X (Twitter), Pinterest, SoundCloud, Spotify, Яндекс Музыка.\n"+
		"Сайта нет в списке? Всё равно кидай: я качаю через yt-dlp, а он знает больше тысячи сайтов.\n"+
		"Я покажу кнопки качества, выбираешь, и я присылаю файл.\n\n"+
		"Звук: MP3 320 или оригинал без пережатия (лучше источника не бывает).\n"+
		"Музыка: ссылки Spotify, Apple Music, Deezer, Шазама, Яндекс Музыки. Нахожу этот трек на YouTube или SoundCloud и присылаю MP3 320 с обложкой.\n"+
		"Можно просто написать название: Скриптонит - Положение.\n\n"+
		"Свой файл: пришли видео, аудио, голосовое или кружок. Достану звук в MP3, обрежу, сделаю голосовое, кружок или гифку, поменяю у трека название и обложку.\n\nЯзык: /language\nТвои данные: /privacy",
		"Send a link: YouTube, Instagram, TikTok, VK Video, Twitch, X (Twitter), Pinterest, SoundCloud, Spotify, Yandex Music.\n"+
			"The site is not in the list? Send it anyway: I download through yt-dlp, and it knows over a thousand sites.\n"+
			"I show quality buttons, you pick one, I send the file.\n\n"+
			"Audio: MP3 320 or the original without re-encoding (nothing beats the source).\n"+
			"Music: Spotify, Apple Music, Deezer, Shazam, Yandex Music links. I find the track on YouTube or SoundCloud and send an MP3 320 with the cover.\n"+
			"Or just write the name: Imagine Dragons - Believer.\n\n"+
			"Your own file: send a video, audio, voice message or circle. I can extract the sound to MP3, cut it, make a voice message, a circle or a GIF, change the title and cover of a track.\n\nLanguage: /language\nYour data: /privacy")
}

func (b *Bot) help(ctx context.Context, user int64) string {
	h := helpText(ctx)
	if b.isOwner(user) {
		h += T(ctx, "\nНастройки бота: /settings", "\nBot settings: /settings")
	}
	return h
}

func (b *Bot) handleMessage(ctx context.Context, m *Message) {
	b.dropOld()
	if b.isOwner(m.From.ID) {
		b.leaveSettings(ctx, m)
		if b.settingsInput(ctx, m) {
			return
		}
	}
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	switch {
	case strings.HasPrefix(text, "/start"), strings.HasPrefix(text, "/help"):
		b.tg.Send(ctx, m.Chat.ID, escape(b.help(ctx, m.From.ID)), 0, langKB())
		return
	case strings.HasPrefix(text, "/language"):
		b.tg.Send(ctx, m.Chat.ID, "🌐 Язык / Language", 0, langKB())
		return
	case strings.HasPrefix(text, "/settings"):
		if b.isOwner(m.From.ID) {
			b.showSettings(ctx, m.Chat.ID, 0)
		}
		return
	}
	if b.editInput(ctx, m) {
		return
	}
	if f, kind := mediaOf(m); f != nil { // свой файл: подпись к нему за ссылку или поиск не считаем
		b.offerFile(ctx, m, f, kind)
		return
	}
	link := urlRe.FindString(text)
	if link == "" {
		// no link: a track name, like "Artist - Title"
		t, ok := textQuery(text)
		if !ok {
			b.tg.Send(ctx, m.Chat.ID, T(ctx, "Кинь ссылку, название трека, видео или аудио 🙂", "Send a link, a track name, a video or audio 🙂"), m.MessageID, nil)
			return
		}
		status, err := b.tg.Send(ctx, m.Chat.ID, T(ctx, "🔍 Ищу…", "🔍 Searching…"), m.MessageID, nil)
		if err != nil {
			return
		}
		pr := b.textProbe(ctx, text, t)
		if pr == nil { // на YouTube пусто: может, найдётся в ТикТоке
			tk := &Keyboard{Rows: [][]Button{{{Text: T(ctx, "🔎 Искать в TikTok", "🔎 Search TikTok"), URL: tiktokSearch(text)}}}}
			b.tg.Edit(ctx, m.Chat.ID, status, T(ctx, "❌ Ничего не нашёл: ", "❌ Nothing found: ")+escape(text), tk)
			return
		}
		b.ask(ctx, m.Chat.ID, status, pr)
		return
	}
	status, err := b.tg.Send(ctx, m.Chat.ID, T(ctx, "🔍 Смотрю ссылку…", "🔍 Looking at the link…"), m.MessageID, nil)
	if err != nil {
		log.Printf("sendMessage: %v", err)
		return
	}
	link = unwrap(ctx, link) // a link copied from Yandex or Google search
	var pr *Probe
	if t, ok := shazamFromText(text); ok && musicService(link) == "shazam" {
		t.Page = link // shared from the Shazam app: the title and artist are in the text
		pr, err = musicProbe(ctx, link, "", []spTrack{t})
	} else {
		pr, err = b.probe(ctx, link)
	}
	if err != nil {
		b.fail(ctx, m.Chat.ID, status, "probe", err)
		return
	}
	b.offer(ctx, m.Chat.ID, status, pr)
}

// offer: один вариант - сразу качаем (для фото и видео сначала спросим, как отправить), иначе кнопки.
func (b *Bot) offer(ctx context.Context, chat, status int64, pr *Probe) {
	if len(pr.Choices) == 1 && !pr.Confirm {
		if needsHow(pr.Choices[0]) {
			b.ask(ctx, chat, status, howProbe(ctx, pr, pr.Choices[0]))
			return
		}
		b.runJob(ctx, chat, status, pr, pr.Choices[0])
		return
	}
	b.ask(ctx, chat, status, pr)
}

// ask кладёт разбор в ожидание и показывает кнопки выбора.
func (b *Bot) ask(ctx context.Context, chat, msg int64, pr *Probe) {
	pid := randHex(4)
	b.mu.Lock()
	b.pending[pid] = pending{time.Now(), pr}
	b.mu.Unlock()
	title := T(ctx, "Что качаем?", "What do we download?")
	if pr.Title != "" {
		title = escape(truncRunes(pr.Title, 200))
	}
	ask := T(ctx, "Выбери качество:", "Pick the quality:")
	switch {
	case pr.Ask != "":
		ask = pr.Ask
	case pr.Confirm:
		ask = T(ctx, "Качаем?", "Download?")
	}
	b.tg.Edit(ctx, chat, msg, "<b>"+title+"</b>\n"+ask, keyboard(ctx, pid, pr))
}

func escape(s string) string { return html.EscapeString(s) }

func truncRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func keyboard(ctx context.Context, pid string, pr *Probe) *Keyboard {
	kb := &Keyboard{}
	var row []Button
	cols := 2
	if pr.OneCol {
		cols = 1
	}
	for i, c := range pr.Choices {
		row = append(row, Button{Text: c.Label, Data: fmt.Sprintf("dl:%s:%d", pid, i)})
		if pr.Cols > 0 && i == 0 { // «Все» - своей строкой, номера - по Cols в ряд
			cols = pr.Cols
			kb.Rows = append(kb.Rows, row)
			row = nil
			continue
		}
		if len(row) == cols {
			kb.Rows = append(kb.Rows, row)
			row = nil
		}
	}
	if row != nil {
		kb.Rows = append(kb.Rows, row)
	}
	if pr.Query != "" && pr.Search != nil { // поиск по словам: листать YouTube и искать в ТикТоке
		var nav []Button
		if pr.Page > 0 {
			nav = append(nav, Button{Text: T(ctx, "◀️ Назад", "◀️ Back"), Data: fmt.Sprintf("pg:%s:%d", pid, pr.Page-1)})
		}
		if pr.Search.hasNext(pr.Page) {
			nav = append(nav, Button{Text: T(ctx, "Ещё с YouTube ▶️", "More from YouTube ▶️"), Data: fmt.Sprintf("pg:%s:%d", pid, pr.Page+1)})
		}
		if nav != nil {
			kb.Rows = append(kb.Rows, nav)
		}
		kb.Rows = append(kb.Rows, []Button{{Text: T(ctx, "🔎 Искать в TikTok", "🔎 Search TikTok"), URL: tiktokSearch(pr.Query)}})
	}
	kb.Rows = append(kb.Rows, []Button{{Text: T(ctx, "✖️ Отмена", "✖️ Cancel"), Data: "x:" + pid}})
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
		b.tg.Answer(ctx, cq.ID, T(ctx, "Отменил", "Cancelled"), false)
		b.tg.Delete(ctx, chat, msg)
	case "dl":
		pr := b.takePending(parts[1])
		idx := -1
		if len(parts) == 3 {
			idx, _ = strconv.Atoi(parts[2])
		}
		if pr == nil || idx < 0 || idx >= len(pr.Choices) {
			b.tg.Answer(ctx, cq.ID, T(ctx, "Кнопки устарели, кинь ссылку ещё раз", "These buttons are old, send the link again"), true)
			return
		}
		b.tg.Answer(ctx, cq.ID, "", false)
		if c := pr.Choices[idx]; c.Mode == "pick" { // выбрал видео из поиска: дальше как со ссылкой
			b.tg.Edit(ctx, chat, msg, T(ctx, "🔍 Смотрю…", "🔍 Looking…"), nil)
			np, err := b.probe(ctx, c.Fmt)
			if err != nil {
				b.fail(ctx, chat, msg, "probe", err)
				return
			}
			b.offer(ctx, chat, msg, np)
			return
		}
		if c := pr.Choices[idx]; needsHow(c) { // выбрал, что качать: теперь как отправить
			b.ask(ctx, chat, msg, howProbe(ctx, pr, c))
			return
		}
		b.runJob(ctx, chat, msg, pr, pr.Choices[idx])
	case "pg":
		pr := b.takePending(parts[1])
		n := -1
		if len(parts) == 3 {
			n, _ = strconv.Atoi(parts[2])
		}
		if pr == nil || pr.Search == nil || n < 0 || n >= maxPages {
			b.tg.Answer(ctx, cq.ID, T(ctx, "Кнопки устарели, напиши ещё раз", "These buttons are old, write again"), true)
			return
		}
		first := pr.Search.get(0)
		np := first.Search.get(n)
		if np == nil {
			b.tg.Answer(ctx, cq.ID, "", false)
			b.tg.Edit(ctx, chat, msg, T(ctx, "🔍 Ищу ещё…", "🔍 Searching more…"), nil)
			np = b.pageProbe(ctx, first, n)
		} else {
			b.tg.Answer(ctx, cq.ID, "", false)
		}
		if np == nil { // дальше пусто: остаёмся на этой странице, «Ещё» уже не покажется
			cp := *pr // копия: у запомненной страницы вопрос остаётся прежним
			np = &cp
			np.Ask = T(ctx, "Дальше на YouTube пусто. Что из этого?", "Nothing further on YouTube. Which one?")
		}
		b.ask(ctx, chat, msg, np)
	case "stop":
		if b.stopJob(chat, msg) {
			b.tg.Answer(ctx, cq.ID, T(ctx, "Останавливаю", "Stopping"), false)
		} else {
			b.tg.Answer(ctx, cq.ID, T(ctx, "Уже не качается", "Not downloading any more"), false)
		}
	case "lng":
		l := parts[1]
		if l != "en" {
			l = "ru"
		}
		b.setUserLang(ctx, cq.From.ID, chat, l)
		ctx = withLang(ctx, l)
		b.tg.Answer(ctx, cq.ID, T(ctx, "Теперь по-русски", "English now"), false)
		b.tg.Edit(ctx, chat, msg, escape(b.help(ctx, cq.From.ID)), langKB())
	case "ed":
		b.tg.Answer(ctx, cq.ID, T(ctx, "Отменил", "Cancelled"), false)
		if e := b.takeEdit(chat); e != nil && e.ask != msg { // кнопка от старого вопроса, новый не трогаем
			b.putEdit(chat, e)
		}
		b.tg.Delete(ctx, chat, msg)
	case "cv":
		b.convertButton(ctx, cq, parts[1])
	case "rel":
		b.releaseButton(ctx, cq, parts[1])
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
	b.tg.Edit(ctx, chat, status, T(ctx, "❌ Что-то сломалось (", "❌ Something broke (")+what+").", nil)
}

func (b *Bot) runJob(parent context.Context, chat, status int64, pr *Probe, ch Choice) {
	ctx, stop := context.WithCancel(parent)
	key := jobKey(chat, status)
	b.jmu.Lock()
	b.jobs[key] = stop
	b.jmu.Unlock()
	defer func() {
		b.jmu.Lock()
		delete(b.jobs, key)
		b.jmu.Unlock()
		stop()
	}()
	stopKB := &Keyboard{Rows: [][]Button{{btn(T(ctx, "✖️ Отмена", "✖️ Cancel"), "stop:job")}}}
	// cancelled: человек нажал «Отмена» (а не бот выключается)
	cancelled := func() bool {
		if ctx.Err() != nil && parent.Err() == nil {
			b.tg.Edit(parent, chat, status, T(ctx, "✖️ Отменил: ", "✖️ Cancelled: ")+escape(ch.Label), nil)
			return true
		}
		return false
	}
	label := escape(ch.Label)
	select {
	case b.sem <- struct{}{}:
	default:
		b.tg.Edit(ctx, chat, status, T(ctx, "⏳ В очереди: ", "⏳ Waiting: ")+label, stopKB)
		select {
		case b.sem <- struct{}{}:
		case <-ctx.Done():
			cancelled()
			return
		}
	}
	defer func() { <-b.sem }()
	b.tg.Edit(ctx, chat, status, T(ctx, "⏬ Качаю: ", "⏬ Downloading: ")+label, stopKB)

	dir := filepath.Join(b.cfg.Work, randHex(8))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.fail(ctx, chat, status, "folder", err)
		return
	}
	defer os.RemoveAll(dir)

	if ch.Mode == "spotify" {
		misses := b.spotifyJob(ctx, chat, status, pr, dir, stopKB)
		if cancelled() {
			return
		}
		switch {
		case len(misses) == 0:
			b.tg.Delete(ctx, chat, status)
			b.noticeRelease(ctx, chat)
		case len(misses) == len(pr.Spotify) && len(misses) == 1:
			var kb *Keyboard
			t := pr.Spotify[0]
			if t.Page != "" && t.Source != "text" {
				kb = &Keyboard{Rows: [][]Button{{{Text: T(ctx, "▶️ Открыть в ", "▶️ Open in ") + serviceName(ctx, t.Source), URL: t.Page}}}}
			}
			b.tg.Edit(ctx, chat, status, T(ctx, "❌ Не нашёл ни на YouTube, ни на SoundCloud: ", "❌ Not found on YouTube or SoundCloud: ")+escape(misses[0]), kb)
		default:
			b.tg.Edit(ctx, chat, status, T(ctx, "⚠️ Не нашёл ни на YouTube, ни на SoundCloud:\n", "⚠️ Not found on YouTube or SoundCloud:\n")+escape(strings.Join(misses, "\n")), nil)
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
					b.tg.Edit(tickCtx, chat, status, "⏬ "+label+" · "+escape(p), stopKB)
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
	if cancelled() {
		return
	}
	if err != nil {
		b.fail(ctx, chat, status, "download", err)
		return
	}
	if ch.AsFile { // оригинал: документом, Telegram не пережимает
		for i := range items {
			if items[i].Kind == "photo" || items[i].Kind == "video" {
				items[i].Kind = "file"
			}
		}
	}
	b.tg.Edit(ctx, chat, status, T(ctx, "📤 Отправляю…", "📤 Sending…"), nil)
	items, skipped, err := b.sendBig(ctx, chat, status, items, stopKB)
	if cancelled() {
		return
	}
	if err == nil && len(items) > 0 {
		var more []string
		more, err = b.sendItems(ctx, chat, items)
		skipped = append(skipped, more...)
	}
	if err != nil {
		b.fail(ctx, chat, status, "send", err)
		return
	}
	if len(skipped) > 0 {
		b.tg.Edit(ctx, chat, status, "⚠️ "+escape(strings.Join(skipped, "\n")), nil)
	} else {
		b.tg.Delete(ctx, chat, status)
	}
	b.noticeRelease(ctx, chat)
}

func jobKey(chat, msg int64) string { return fmt.Sprintf("%d:%d", chat, msg) }

// stopJob: «Отмена» на сообщении с ходом скачивания.
func (b *Bot) stopJob(chat, msg int64) bool {
	b.jmu.Lock()
	defer b.jmu.Unlock()
	if stop, ok := b.jobs[jobKey(chat, msg)]; ok {
		stop()
		return true
	}
	return false
}
