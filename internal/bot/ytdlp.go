package bot

// Разбор ссылки и скачивание через официальный файл yt-dlp (yt-dlp_linux_aarch64).
// yt-dlp - YouTube, Instagram, TikTok, Pinterest, SoundCloud, Yandex Music and hundreds of other sites.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Failed - ошибка с понятной причиной: её текст уходит пользователю.
type Failed struct{ Msg string }

func (f *Failed) Error() string { return f.Msg }

type Choice struct {
	Label string // текст кнопки
	Mode  string // video | mp3 | orig | best | spotify | insta
	Fmt   string // строка формата yt-dlp (для video), номер части (для insta)
	Size  int64  // примерный размер в байтах, 0 - неизвестен

	How    bool // уже спросили, как отправить
	AsFile bool // фото и видео - документом: Telegram их не пережимает
}

// needsHow: фото и видео - спросить «сжатием или файлом». Музыку Telegram не пережимает, её не спрашиваем.
func needsHow(c Choice) bool {
	return !c.How && (c.Mode == "video" || c.Mode == "best" || c.Mode == "insta")
}

// howProbe - второй вопрос: как отправить выбранное.
func howProbe(ctx context.Context, pr *Probe, c Choice) *Probe {
	media, file := c, c
	media.How, file.How, file.AsFile = true, true, true
	media.Label = T(ctx, "🖼 Обычно, со сжатием", "🖼 As usual, compressed")
	file.Label = T(ctx, "📎 Файлом, оригинал", "📎 As a file, original")
	np := *pr
	np.Confirm, np.Cols = true, 0
	np.Ask = T(ctx, "Как отправить?", "How to send it?")
	np.Choices = []Choice{media, file}
	return &np
}

type Probe struct {
	URL     string
	Title   string
	Choices []Choice
	Spotify []spTrack // треки Spotify (Mode spotify)
	Insta   []igMedia // части поста Instagram (Mode insta)
	Ask     string    // свой вопрос над кнопками вместо «Выбери качество»
	Cols    int       // кнопок в ряд после первой (0 - по две)
	OneCol  bool      // все кнопки по одной в ряд (длинные названия)
	Confirm bool      // спросить кнопкой, даже если вариант один (альбом/плейлист)
	Query   string    // поиск по словам: что искали (для листания и ТикТока)
	Page    int       // номер страницы поиска, с нуля
	Search  *pages    // все страницы этого поиска, чтобы листать назад без нового поиска
}

type Item struct {
	Path      string
	Kind      string // video | audio | photo | file
	Title     string
	Performer string
	Duration  int
	Width     int
	Height    int
	Thumb     string
	Caption   string
}

type ytFormat struct {
	FormatID string  `json:"format_id"`
	Ext      string  `json:"ext"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	VCodec   string  `json:"vcodec"`
	ACodec   string  `json:"acodec"`
	TBR      float64 `json:"tbr"`
	Note     string  `json:"format_note"`
	Size     float64 `json:"filesize"`
	SizeAbt  float64 `json:"filesize_approx"`
}

// watermarked: TikTok и похожие сайты иногда отдают ещё и версию с логотипом поверх кадра,
// yt-dlp помечает её в format_note. Такие форматы не берём никогда.
func watermarked(f ytFormat) bool {
	return strings.Contains(strings.ToLower(f.Note), "watermark")
}

type ytInfo struct {
	Type     string     `json:"_type"`
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Ext      string     `json:"ext"`
	Track    string     `json:"track"`
	Artist   string     `json:"artist"`
	Uploader string     `json:"uploader"`
	Duration float64    `json:"duration"`
	Width    int        `json:"width"`
	Height   int        `json:"height"`
	Filepath string     `json:"filepath"`
	Formats  []ytFormat `json:"formats"`
	Entries  []*ytInfo  `json:"entries"`
}

var (
	stdP      = []int{2160, 1440, 1080, 720, 480, 360, 240} // «p» = короткая сторона кадра
	videoExt  = map[string]bool{"mp4": true, "mkv": true, "webm": true, "mov": true}
	audioExt  = map[string]bool{"mp3": true, "m4a": true, "opus": true, "ogg": true, "flac": true, "wav": true, "aac": true}
	imageExt  = map[string]bool{"jpg": true, "jpeg": true, "png": true, "webp": true, "gif": true}
	spotHosts = []string{"open.spotify.com", "spotify.link", "spotify.app.link"}
	idInName  = regexp.MustCompile(`\[([^\[\]]+)\]$`)
)

const maxButtons = 4

func isSpotify(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, s := range spotHosts {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return false
}

func pOf(f ytFormat) int {
	if f.Width > 0 && f.Height > 0 {
		return min(f.Width, f.Height)
	}
	if f.Height > 0 {
		return f.Height
	}
	return f.Width
}

func stdOf(p int) int {
	for _, s := range stdP {
		if float64(p) >= float64(s)*0.9 {
			return s
		}
	}
	return p
}

func isAvc(f ytFormat) bool {
	return strings.HasPrefix(f.VCodec, "avc1") || strings.HasPrefix(f.VCodec, "h264")
}

// better: H.264 (играет везде, в том числе на iPhone) → больше кадр → больше битрейт.
func better(a, b ytFormat) bool {
	if isAvc(a) != isAvc(b) {
		return isAvc(a)
	}
	if pOf(a) != pOf(b) {
		return pOf(a) > pOf(b)
	}
	return a.TBR > b.TBR
}

// videoChoices: по кнопке на каждое качество, от большего к меньшему. Сколько из них показать, решает fitChoices.
func videoChoices(formats []ytFormat, maxP int, dur float64) []Choice {
	var video []ytFormat
	for _, f := range formats {
		if f.VCodec != "none" && pOf(f) > 0 && f.FormatID != "" && !watermarked(f) {
			video = append(video, f)
		}
	}
	if len(video) == 0 {
		return nil
	}
	var under []ytFormat
	for _, f := range video {
		if float64(pOf(f)) <= float64(maxP)*1.05 {
			under = append(under, f)
		}
	}
	if len(under) == 0 { // всё выше потолка - берём самый маленький
		low := video[0]
		for _, f := range video[1:] {
			if pOf(f) < pOf(low) {
				low = f
			}
		}
		under = []ytFormat{low}
	}
	best := map[int]ytFormat{}
	for _, f := range under {
		s := stdOf(pOf(f))
		if cur, ok := best[s]; !ok || better(f, cur) {
			best[s] = f
		}
	}
	keys := make([]int, 0, len(best))
	for k := range best {
		keys = append(keys, k)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(keys)))
	sound := audioSize(formats, dur)
	out := make([]Choice, 0, len(keys))
	for _, s := range keys {
		f := best[s]
		size := sizeOf(f, dur)
		fmtStr := f.FormatID + "/" + f.FormatID + "+bestaudio"
		if f.ACodec == "none" {
			fmtStr = fmt.Sprintf("%[1]s+bestaudio[ext=m4a]/%[1]s+bestaudio/%[1]s", f.FormatID)
			if size > 0 {
				size += sound
			}
		}
		out = append(out, Choice{Label: fmt.Sprintf("🎬 %dp", s), Mode: "video", Fmt: fmtStr, Size: size})
	}
	return out
}

// reason переводит хвост ошибки yt-dlp в понятную фразу.
func reason(ctx context.Context, stderr string) string {
	low := strings.ToLower(stderr)
	switch {
	case strings.Contains(low, "yandexmusic") && (strings.Contains(low, "451") || strings.Contains(low, "country") || strings.Contains(low, "region") || strings.Contains(low, "geo")):
		return T(ctx, "Яндекс Музыка не работает из страны, где стоит этот компьютер. Она открывается только в России и некоторых странах СНГ.",
			"Yandex Music does not work from the country this computer is in. It opens only in Russia and some CIS countries.")
	case strings.Contains(low, "geo restrict"), strings.Contains(low, "not available in your country"), strings.Contains(low, "from your location"):
		return T(ctx, "Сайт не отдаёт это в страну, где стоит этот компьютер.", "The site does not serve this to the country this computer is in.")
	case strings.Contains(low, "unsupported url"):
		return T(ctx, "Этот сайт или тип ссылки не поддерживается.", "This site or link type is not supported.")
	case strings.Contains(low, "[instagram]") && strings.Contains(low, "no video formats"):
		return T(ctx, "Инста сейчас не отдала этот пост. Попробуй ещё раз через минуту.",
			"Instagram did not give this post right now. Try again in a minute.")
	case strings.Contains(low, "follow this account"), strings.Contains(low, "registered users"),
		strings.Contains(low, "private account"):
		return T(ctx, "Этот аккаунт закрыт, к сожалению, мы не можем это скачать.",
			"This account is private, sorry, we cannot download it.")
	case strings.Contains(low, "confirm your age"), strings.Contains(low, "age-restricted"),
		strings.Contains(low, "inappropriate for some users"):
		return T(ctx, "Видео с ограничением по возрасту: сайт отдаёт его только тем, кто вошёл в аккаунт. Бот в аккаунты не входит.",
			"This video is age-restricted: the site gives it only to signed-in users. The bot does not sign in.")
	case strings.Contains(low, "login"), strings.Contains(low, "rate-limit"),
		strings.Contains(low, "rate limit"), strings.Contains(low, "sign in"):
		return T(ctx, "Сайт просит войти в аккаунт (Instagram так иногда делает). Попробуй позже ещё раз.", "The site asks to log in (Instagram does this sometimes). Try again later.")
	case strings.Contains(low, "private"):
		return T(ctx, "Это закрытый аккаунт или видео.", "This account or video is private.")
	case strings.Contains(low, "not available"), strings.Contains(low, "removed"), strings.Contains(low, "404"):
		return T(ctx, "Материал недоступен или удалён.", "Not available or removed.")
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	last = strings.TrimPrefix(last, "ERROR: ")
	if last == "" {
		last = T(ctx, "неизвестная ошибка", "unknown error")
	}
	if r := []rune(last); len(r) > 300 {
		last = string(r[:300])
	}
	return last
}

func (b *Bot) commonArgs() []string {
	return []string{
		"--no-config", "--ignore-config", // никаких чужих файлов настроек
		"--no-playlist", "--playlist-end", strconv.Itoa(b.cfg.MaxItems),
		"--ffmpeg-location", b.cfg.FFmpeg,
		"--socket-timeout", "30", "--retries", "3", "--fragment-retries", "5",
		"--concurrent-fragments", "8", "--no-mtime", "--no-warnings",
	}
}

// tail - последние байты stderr, чтобы не держать в памяти всё.
type tail struct{ buf []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 8192 {
		t.buf = t.buf[len(t.buf)-8192:]
	}
	return len(p), nil
}

// ytFast: YouTube без лишних запросов (страница видео, настройки клиентов) - разбор 2,9 с вместо 5,6
// на Pi (замер 19.12), форматы звука те же. Если YouTube что-то поменяет - повтор без него.
var ytFast = []string{"--extractor-args", "youtube:player_skip=webpage,configs"}

var ytHosts = []string{"youtube.com", "youtu.be", "youtube-nocookie.com"}

func isYouTube(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, s := range ytHosts {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return false
}

// attempt - один вариант запуска yt-dlp; при неудаче пробуем следующий.
type attempt struct{ fast, aria bool }

// attempts: YouTube - быстрый режим, потом обычный; aria2 на YouTube не используем
// (YouTube режет многопоточность: 20 с вместо 3 на замере 19.12). Другие сайты - aria2, потом без него.
func (b *Bot) attempts(link string) []attempt {
	if isYouTube(link) {
		return []attempt{{fast: true}, {}}
	}
	if b.cfg.Aria2 {
		return []attempt{{aria: true}, {}}
	}
	return []attempt{{}}
}

func (b *Bot) probe(ctx context.Context, link string) (*Probe, error) {
	if isSpotify(link) {
		return b.probeSpotify(ctx, link)
	}
	if s := musicService(link); s != "" {
		return b.probeMusic(ctx, link, s)
	}
	var insta []igMedia
	var owner string
	code := instaShortcode(link)
	if code == "" {
		if code = instaResolve(ctx, link); code == "" && isInstagram(link) {
			log.Printf("instagram: no post code in %s", link)
		}
	}
	if code != "" {
		var err error
		insta, owner, err = instaPost(ctx, code)
		if err != nil {
			log.Printf("instagram %s: %v", code, err)
		} else if hasPhoto(insta) {
			return instaProbe(ctx, link, insta, owner, b.cfg.MaxItems), nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var lastErr string
	for _, at := range b.attempts(link) {
		args := b.commonArgs()
		if at.fast {
			args = append(args, ytFast...)
		}
		args = append(args, "-J", "--", link)
		cmd := exec.CommandContext(ctx, b.cfg.YtDlp, args...)
		var out bytes.Buffer
		errT := &tail{}
		cmd.Stdout, cmd.Stderr = &out, errT
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return nil, &Failed{T(ctx, "Сайт долго не отвечает, попробуй ещё раз.", "The site is too slow to answer, try again.")}
			}
			lastErr = string(errT.buf)
			continue
		}
		var info ytInfo
		if err := json.Unmarshal(out.Bytes(), &info); err != nil {
			return nil, fmt.Errorf("yt-dlp answer: %w", err)
		}
		return makeProbe(ctx, link, &info, b.cfg.MaxP, b.oneFile()), nil
	}
	if len(insta) > 0 { // yt-dlp упёрся (Инста часто просит войти), видео есть на странице поста
		return instaProbe(ctx, link, insta, owner, b.cfg.MaxItems), nil
	}
	return nil, &Failed{reason(ctx, lastErr)}
}

func makeProbe(ctx context.Context, link string, info *ytInfo, maxP int, limit int64) *Probe {
	var entries []*ytInfo
	for _, e := range info.Entries {
		if e != nil {
			entries = append(entries, e)
		}
	}
	if info.Type == "playlist" || len(entries) > 0 {
		if len(entries) == 1 {
			info = entries[0]
		} else {
			title := info.Title
			if title == "" {
				title = T(ctx, "Подборка", "Collection")
			}
			return &Probe{URL: link, Title: title, Choices: []Choice{{Label: fmt.Sprintf(T(ctx, "📥 Всё (%d)", "📥 All (%d)"), len(entries)), Mode: "best"}}}
		}
	}
	formats := info.Formats
	if len(formats) == 0 {
		formats = []ytFormat{{FormatID: "0", Ext: info.Ext, Width: info.Width, Height: info.Height}}
	}
	mp3 := Choice{Label: "🎵 MP3 320", Mode: "mp3", Size: int64(info.Duration * 40000)} // 320 кбит/с
	if v := videoChoices(formats, maxP, info.Duration); len(v) > 0 {
		pr := &Probe{URL: link, Title: info.Title, Choices: append(fitChoices(ctx, v, limit), mp3)}
		markParts(ctx, pr, limit)
		return pr
	}
	if imageExt[strings.ToLower(info.Ext)] {
		return &Probe{URL: link, Title: info.Title, Choices: []Choice{{Label: T(ctx, "🖼 Картинка", "🖼 Picture"), Mode: "best"}}}
	}
	pr := &Probe{URL: link, Title: info.Title, Choices: []Choice{
		mp3,
		{Label: T(ctx, "🎧 Оригинал без пережатия", "🎧 Original, no re-encoding"), Mode: "orig"},
	}}
	markParts(ctx, pr, limit)
	return pr
}

func modeArgs(ch Choice) []string {
	thumb := []string{"--write-thumbnail", "--convert-thumbnails", "jpg"}
	switch ch.Mode {
	case "video":
		return append([]string{"-f", ch.Fmt, "--merge-output-format", "mp4"}, thumb...)
	case "mp3":
		// compression_level 9 - быстрый режим lame: 2,5 с вместо 4,6, те же 320 кбит/с
		return append([]string{"-f", "bestaudio/best", "-x", "--audio-format", "mp3", "--audio-quality", "320K",
			"--postprocessor-args", "ExtractAudio+ffmpeg_o:-compression_level 9",
			"--embed-metadata", "--embed-thumbnail"}, thumb...)
	case "orig":
		return append([]string{"-f", "bestaudio[ext=m4a]/bestaudio/best", "-x", "--audio-format", "best",
			"--embed-metadata"}, thumb...)
	default: // best: карусель, картинка
		return []string{"-f", noMark("bv*[vcodec^=avc1]+ba") + "/" + noMark("bv*+ba") + "/" + noMark("b") + "/b",
			"--merge-output-format", "mp4"}
	}
}

// noMark добавляет к выбору yt-dlp «без вотермарка»; последний запасной вариант в modeArgs - без фильтра,
// на случай, если фильтр выкинет всё. «?» пропускает форматы, где format_note нет совсем.
func noMark(sel string) string {
	const f = "[format_note!*=?watermark]"
	if i := strings.Index(sel, "+"); i > 0 {
		return sel[:i] + f + sel[i:]
	}
	return sel + f
}

const infoFile = ".info.jsonl"

func (b *Bot) download(ctx context.Context, pr *Probe, ch Choice, dir string, progress func(string)) ([]Item, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if ch.Mode == "insta" {
		return instaDownload(ctx, pr, ch, dir, progress)
	}
	args := append(b.commonArgs(), modeArgs(ch)...)
	args = append(args,
		"-o", filepath.Join(dir, "%(title).70B [%(id)s].%(ext)s"),
		"--print-to-file", "after_move:%()j", filepath.Join(dir, infoFile),
		"--quiet", "--progress", "--newline",
		"--progress-template", "download:@@%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s",
	)
	tries := b.attempts(pr.URL)
	var lastErr string
	for i, at := range tries {
		run := append([]string{}, args...)
		if at.fast {
			run = append(run, ytFast...)
		}
		if at.aria {
			run = append(run, "--downloader", "http:aria2c", "--downloader-args",
				"aria2c:-x "+b.cfg.Aria2Conn+" -s "+b.cfg.Aria2Conn+" -k 1M --summary-interval=0 --console-log-level=warn --quiet=true")
		}
		run = append(run, "--", pr.URL)
		errText, err := b.runYtDlp(ctx, run, progress)
		if err == nil {
			return collect(ctx, dir, b.cfg.FFmpeg)
		}
		if ctx.Err() != nil {
			return nil, &Failed{T(ctx, "Скачивание шло больше 30 минут, остановил.", "The download took over 30 minutes, stopped it.")}
		}
		lastErr = errText
		if i < len(tries)-1 { // недокачанное - в мусор, пробуем следующий вариант
			clearDir(dir)
		}
	}
	return nil, &Failed{reason(ctx, lastErr)}
}

func (b *Bot) runYtDlp(ctx context.Context, args []string, progress func(string)) (string, error) {
	cmd := exec.CommandContext(ctx, b.cfg.YtDlp, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	errT := &tail{}
	cmd.Stderr = errT
	if err := cmd.Start(); err != nil {
		return "", err
	}
	sc := bufio.NewScanner(stdout)
	pt := &progTrack{}
	for sc.Scan() {
		if s, ok := strings.CutPrefix(sc.Text(), "@@"); ok {
			if t := pt.text(ctx, s); t != "" {
				progress(t)
			}
		}
	}
	err = cmd.Wait()
	return string(errT.buf), err
}

func num(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}

// progressText: «downloaded|total|estimate|speed» → «45% из 30 МБ · 5.1 МБ/с».
// progTrack делает ход скачивания ровным. yt-dlp качает видео и звук отдельными файлами
// (на втором счёт начинается с нуля), а у роликов из кусков оценка размера по ходу растёт
// (процент проседает). Новый файл показываем как «часть 2», внутри файла процент назад не идёт.
type progTrack struct {
	part     int
	lastDone float64
	lastPct  float64
	maxTotal float64
}

func (pt *progTrack) text(ctx context.Context, s string) string {
	p := strings.Split(s, "|")
	if len(p) != 4 {
		return ""
	}
	done, total, speed := num(p[0]), num(p[1]), num(p[3])
	if total == 0 {
		total = num(p[2])
	}
	if pt.part == 0 {
		pt.part = 1
	}
	if pt.lastDone > 0 && done < pt.lastDone/2 { // начался следующий файл
		pt.part++
		pt.lastPct, pt.maxTotal = 0, 0
	}
	pt.lastDone = done
	var parts []string
	if pt.part > 1 {
		parts = append(parts, fmt.Sprintf(T(ctx, "часть %d", "part %d"), pt.part))
	}
	if total > 0 {
		if done >= total {
			return T(ctx, "собираю файл…", "putting the file together…")
		}
		pct := done * 100 / total
		if pct < pt.lastPct {
			pct = pt.lastPct
		}
		pt.lastPct = pct
		pt.maxTotal = max(pt.maxTotal, total)
		parts = append(parts, fmt.Sprintf(T(ctx, "%.0f%% из %.0f МБ", "%.0f%% of %.0f MB"), pct, pt.maxTotal/1e6))
	}
	if speed > 0 {
		parts = append(parts, fmt.Sprintf(T(ctx, "%.1f МБ/с", "%.1f MB/s"), speed/1e6))
	}
	return strings.Join(parts, " · ")
}

// progressText - один кусок хода без памяти (для тестов и одиночных строк).
func progressText(ctx context.Context, s string) string { return (&progTrack{}).text(ctx, s) }

func clearDir(dir string) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}

func extOf(p string) string { return strings.ToLower(strings.TrimPrefix(filepath.Ext(p), ".")) }

func collect(ctx context.Context, dir, ffmpeg string) ([]Item, error) {
	byID := map[string]*ytInfo{}
	if data, err := os.ReadFile(filepath.Join(dir, infoFile)); err == nil {
		for _, line := range bytes.Split(data, []byte("\n")) {
			var in ytInfo
			if json.Unmarshal(line, &in) == nil && in.ID != "" {
				byID[in.ID] = &in
			}
		}
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	stems := map[string]bool{}
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, ".") || strings.HasSuffix(n, ".tg.jpg") {
			continue
		}
		names = append(names, n)
		if x := extOf(n); videoExt[x] || audioExt[x] {
			stems[strings.TrimSuffix(n, filepath.Ext(n))] = true
		}
	}
	sort.Strings(names)
	var items []Item
	for _, n := range names {
		x := extOf(n)
		stem := strings.TrimSuffix(n, filepath.Ext(n))
		if imageExt[x] && stems[stem] {
			continue // это обложка, а не отдельная картинка
		}
		it := Item{Path: filepath.Join(dir, n), Kind: "file", Title: stem}
		if m := idInName.FindStringSubmatch(stem); m != nil {
			if in := byID[m[1]]; in != nil {
				it.Title = firstNonEmpty(in.Track, in.Title, stem)
				it.Performer = firstNonEmpty(in.Artist, in.Uploader)
				it.Duration = int(in.Duration)
				it.Width, it.Height = in.Width, in.Height
			}
		}
		switch {
		case videoExt[x]:
			it.Kind = "video"
		case audioExt[x]:
			it.Kind = "audio"
		case imageExt[x]:
			it.Kind = "photo"
		}
		if it.Kind == "video" || it.Kind == "audio" {
			if th := filepath.Join(dir, stem+".jpg"); fileExists(th) {
				it.Thumb = tgThumb(ffmpeg, th)
			}
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return nil, &Failed{T(ctx, "Скачалось пусто: возможно, сайт отдал только превью.", "Nothing was downloaded: the site may have given only a preview.")}
	}
	return items, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// tgThumb: Telegram берёт обложку только JPEG до 320 px и 200 КБ.
func tgThumb(ffmpeg, src string) string {
	dst := strings.TrimSuffix(src, ".jpg") + ".tg.jpg"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-y", "-i", src,
		"-vf", "scale=320:320:force_original_aspect_ratio=decrease", "-q:v", "5", dst)
	if err := cmd.Run(); err != nil {
		return ""
	}
	if st, err := os.Stat(dst); err != nil || st.Size() >= 200_000 {
		return ""
	}
	return dst
}
