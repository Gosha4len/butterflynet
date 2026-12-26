package bot

// Spotify без spotdl и без аккаунта: из публичной страницы-плеера Spotify (open.spotify.com/embed/...)
// берём исполнителя, название, длительность и обложку; тот же трек ищем на YouTube через yt-dlp,
// выбираем по длительности/исполнителю/названию; качаем MP3 320 и прописываем теги и обложку из Spotify.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const spotifyUA = "Mozilla/5.0 (X11; Linux aarch64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

type spTrack struct {
	ID      string
	Title   string
	Artists []string
	DurMS   int
	Cover   string
	Album   string
	Full    bool   // data already from the track page (not from an album or playlist list)
	Source  string // spotify | apple | deezer | yandex | text
	Page    string // the track page on its service, for the "open it there" button
}

func (t spTrack) artist() string { return strings.Join(t.Artists, ", ") }

func (t spTrack) display() string {
	if a := t.artist(); a != "" {
		return a + " - " + t.Title
	}
	return t.Title
}

type spImage struct {
	URL      string `json:"url"`
	MaxWidth int    `json:"maxWidth"`
}

type spEntity struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Artists  []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Duration  int `json:"duration"`
	TrackList []struct {
		URI        string `json:"uri"`
		Title      string `json:"title"`
		Subtitle   string `json:"subtitle"`
		Duration   int    `json:"duration"`
		IsPlayable bool   `json:"isPlayable"`
	} `json:"trackList"`
	VisualIdentity struct {
		Image []spImage `json:"image"`
	} `json:"visualIdentity"`
	CoverArt *struct {
		Sources []struct {
			URL string `json:"url"`
		} `json:"sources"`
	} `json:"coverArt"`
}

var (
	spID     = regexp.MustCompile(`^[A-Za-z0-9]{22}$`)
	nextData = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__" type="application/json">(.*?)</script>`)
	badWords = []string{"live", "cover", "karaoke", "remix", "sped up", "slowed", "nightcore", "instrumental", "inst", "mr", "minus", "минус", "минусовка", "8d", "reverb", "acoustic", "концерт", "кавер",
		"stage", "fancam", "performance", "직캠", "무대", "방송", "가요대축제", "뮤직뱅크", "인기가요", "음악중심"}
	spotClient = &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !isSpotify(req.URL.String()) {
				return errors.New("redirect away from Spotify")
			}
			return nil
		},
	}
)

// spotifyRef достаёт из ссылки тип (track/album/playlist) и ID; короткие ссылки spotify.link раскрывает.
func spotifyRef(ctx context.Context, link string) (string, string, error) {
	u, err := url.Parse(link)
	if err != nil {
		return "", "", err
	}
	if strings.ToLower(u.Hostname()) != "open.spotify.com" {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		req.Header.Set("User-Agent", spotifyUA)
		resp, err := spotClient.Do(req)
		if err != nil {
			return "", "", &Failed{T(ctx, "Не получилось раскрыть короткую ссылку Spotify.", "Could not open the short Spotify link.")}
		}
		resp.Body.Close()
		u = resp.Request.URL
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		switch parts[i] {
		case "track", "album", "playlist":
			if spID.MatchString(parts[i+1]) {
				return parts[i], parts[i+1], nil
			}
		}
	}
	return "", "", &Failed{T(ctx, "Это ссылка Spotify не на трек, альбом или плейлист.", "This Spotify link is not a track, album or playlist.")}
}

func spGet(ctx context.Context, link string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", spotifyUA)
	req.Header.Set("Accept-Language", "en")
	resp, err := spotClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Spotify answered %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func fetchEmbed(ctx context.Context, kind, id string) (*spEntity, error) {
	body, err := spGet(ctx, "https://open.spotify.com/embed/"+kind+"/"+id, 8<<20)
	if err != nil {
		return nil, err
	}
	return parseEmbed(body)
}

func parseEmbed(body []byte) (*spEntity, error) {
	m := nextData.FindSubmatch(body)
	if m == nil {
		return nil, errors.New("no data on the Spotify page")
	}
	var d struct {
		Props struct {
			PageProps struct {
				State struct {
					Data struct {
						Entity spEntity `json:"entity"`
					} `json:"data"`
				} `json:"state"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(m[1], &d); err != nil {
		return nil, err
	}
	e := d.Props.PageProps.State.Data.Entity
	if e.Type == "" {
		return nil, errors.New("Spotify gave no data")
	}
	return &e, nil
}

func (e *spEntity) cover() string {
	best := ""
	w := -1
	for _, im := range e.VisualIdentity.Image {
		if im.MaxWidth > w {
			best, w = im.URL, im.MaxWidth
		}
	}
	if best == "" && e.CoverArt != nil && len(e.CoverArt.Sources) > 0 {
		best = e.CoverArt.Sources[0].URL
	}
	return best
}

func (e *spEntity) name() string { return firstNonEmpty(e.Name, e.Title) }

func trackFromEntity(e *spEntity) spTrack {
	t := spTrack{ID: e.ID, Title: e.name(), DurMS: e.Duration, Cover: e.cover(), Full: true, Source: "spotify",
		Page: "https://open.spotify.com/track/" + e.ID}
	for _, a := range e.Artists {
		t.Artists = append(t.Artists, a.Name)
	}
	return t
}

func (b *Bot) probeSpotify(ctx context.Context, link string) (*Probe, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	kind, id, err := spotifyRef(ctx, link)
	if err != nil {
		return nil, err
	}
	e, err := fetchEmbed(ctx, kind, id)
	if err != nil {
		return nil, &Failed{T(ctx, "Spotify не отдал данные по ссылке (", "Spotify gave no data for the link (") + err.Error() + ")."}
	}
	choice := Choice{Label: "🎵 MP3 320", Mode: "spotify"}
	if kind == "track" {
		t := trackFromEntity(e)
		return &Probe{URL: link, Title: t.display(), Choices: []Choice{choice}, Spotify: []spTrack{t}}, nil
	}
	cover := e.cover()
	var tracks []spTrack
	for _, it := range e.TrackList {
		tid := strings.TrimPrefix(it.URI, "spotify:track:")
		if !spID.MatchString(tid) || !it.IsPlayable {
			continue
		}
		t := spTrack{ID: tid, Title: it.Title, DurMS: it.Duration, Cover: cover, Source: "spotify", Page: "https://open.spotify.com/track/" + tid}
		if it.Subtitle != "" {
			t.Artists = strings.Split(it.Subtitle, ", ")
		}
		if kind == "album" {
			t.Album = e.name()
		}
		tracks = append(tracks, t)
		if len(tracks) >= b.cfg.SpotifyMax {
			break
		}
	}
	if len(tracks) == 0 {
		return nil, &Failed{T(ctx, "В этом альбоме или плейлисте не нашлось треков.", "No tracks in this album or playlist.")}
	}
	choice.Label = fmt.Sprintf(T(ctx, "📥 Все треки (%d), MP3 320", "📥 All tracks (%d), MP3 320"), len(tracks))
	title := e.name()
	if e.Subtitle != "" {
		title += " · " + e.Subtitle
	}
	return &Probe{URL: link, Title: title, Choices: []Choice{choice}, Spotify: tracks, Confirm: true}, nil
}

// ---------- поиск того же трека на YouTube ----------

type ytCand struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Duration float64 `json:"duration"`
	Channel  string  `json:"channel"`
	Uploader string  `json:"uploader"`
	URL      string  `json:"url"`
	Site     string  `json:"-"` // youtube | soundcloud
}

func (c ytCand) link() string {
	if c.Site == "soundcloud" {
		return c.URL
	}
	return "https://www.youtube.com/watch?v=" + c.ID
}

func (c ytCand) who() string { return firstNonEmpty(c.Channel, c.Uploader) }

func norm(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// baseTitle: «Song (feat. X) - Remastered» → «song».
func baseTitle(s string) string {
	for _, sep := range []string{" (", " [", " - "} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	return norm(s)
}

func hasWord(text, w string) bool {
	return strings.Contains(" "+norm(text)+" ", " "+norm(w)+" ")
}

// score: меньше - лучше. Второе значение - уверены ли, что это тот трек.
func score(t spTrack, c ytCand) (float64, bool) {
	target := float64(t.DurMS) / 1000
	diff := math.Abs(c.Duration - target)
	switch {
	case target == 0: // a text search: the length is unknown
		diff = 0
	case c.Duration == 0:
		diff = 60
	}
	tol := math.Max(8, target*0.06)
	s := diff
	// поиск по тексту без тире («Скриптонит положение»): исполнителя отдельно не знаем,
	// уверены, если все слова запроса есть в названии видео или имени канала
	words := target == 0 && len(t.Artists) == 0 && allWords(t.Title, c.Title+" "+c.who())
	sure := diff <= tol && (target > 0 || len(t.Artists) > 0 || words)
	if c.Site == "soundcloud" {
		s += 3 // YouTube usually has better sound; SoundCloud wins when YouTube has nothing close
	}
	if !sure {
		s += 40
	}
	if !words && !strings.Contains(norm(c.Title), baseTitle(t.Title)) {
		s += 25
		sure = false
	}
	ch := norm(strings.TrimSuffix(c.who(), " - Topic"))
	if strings.HasSuffix(c.Channel, " - Topic") {
		s -= 6 // «Topic» - официальная звуковая дорожка из YouTube Music, без вступлений
	}
	artistFound := len(t.Artists) == 0
	for _, a := range t.Artists {
		if na := norm(a); na != "" && (strings.Contains(ch, na) || strings.Contains(norm(c.Title), na)) {
			s -= 4
			artistFound = true
			break
		}
	}
	if !artistFound && target == 0 {
		sure = false // a text search without the artist in the result: show what was found
	}
	for _, w := range badWords {
		if hasWord(c.Title, w) && !hasWord(t.Title+" "+t.artist(), w) { // «Mr. Kitty» - не минусовка
			s += 30
		}
	}
	return s, sure
}

// isPreview: without a paid plan SoundCloud gives only a 30-second clip of official tracks.
func isPreview(t spTrack, c ytCand) bool {
	return c.Site == "soundcloud" && c.Duration > 0 && c.Duration <= 31 && (t.DurMS == 0 || t.DurMS > 40000)
}

func pick(t spTrack, cands []ytCand) (ytCand, bool, bool) {
	var best ytCand
	bestS, bestSure, found := math.Inf(1), false, false
	for _, c := range cands {
		if c.ID == "" || isPreview(t, c) {
			continue
		}
		s, sure := score(t, c)
		if s < bestS {
			best, bestS, bestSure, found = c, s, sure, true
		}
	}
	return best, bestSure, found
}

func (b *Bot) siteSearch(ctx context.Context, prefix, site, query string) ([]ytCand, error) {
	return b.siteSearchRange(ctx, prefix, site, query, 1, 8)
}

// siteSearchRange берёт результаты поиска с номера from по номер to (с единицы).
func (b *Bot) siteSearchRange(ctx context.Context, prefix, site, query string, from, to int) ([]ytCand, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.cfg.YtDlp, "--ignore-config", "--no-warnings", "--flat-playlist", "-J",
		"--playlist-start", strconv.Itoa(from), "--playlist-end", strconv.Itoa(to),
		"--socket-timeout", "20", "--", prefix+query)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var res struct {
		Entries []ytCand `json:"entries"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	for i := range res.Entries {
		res.Entries[i].Site = site
		if site == "soundcloud" && res.Entries[i].ID == "" {
			res.Entries[i].ID = res.Entries[i].URL
		}
	}
	return res.Entries, nil
}

func (b *Bot) ytSearch(ctx context.Context, query string) ([]ytCand, error) {
	return b.siteSearch(ctx, "ytsearch8:", "youtube", query)
}

// findTrack searches YouTube and SoundCloud at the same time. If YouTube gives a sure match
// it does not wait for SoundCloud.
func (b *Bot) findTrack(ctx context.Context, t spTrack) (ytCand, bool, bool) {
	q := t.Title
	if a := t.artist(); a != "" {
		q = a + " - " + t.Title
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type res struct {
		site  string
		cands []ytCand
	}
	ch := make(chan res, 2)
	go func() { c, _ := b.siteSearch(ctx, "ytsearch8:", "youtube", q); ch <- res{"youtube", c} }()
	go func() { c, _ := b.siteSearch(ctx, "scsearch6:", "soundcloud", q); ch <- res{"soundcloud", c} }()
	var all []ytCand
	for i := 0; i < 2; i++ {
		r := <-ch
		all = append(all, r.cands...)
		if r.site == "youtube" {
			if c, sure, ok := pick(t, r.cands); ok && sure {
				return c, true, true
			}
		}
	}
	return pick(t, all)
}

// ---------- скачивание ----------

var badFileChars = strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", `"`, "'", "<", "_", ">", "_", "|", "_", "\n", " ", "\r", " ")

func safeName(s string) string {
	s = strings.TrimSpace(badFileChars.Replace(s))
	s = strings.TrimLeft(s, ".")
	if s == "" {
		s = "track"
	}
	return truncRunes(s, 100)
}

func coverAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, ok := range []string{".spotifycdn.com", ".scdn.co", ".mzstatic.com", ".dzcdn.net", ".yandex.net"} {
		if strings.HasSuffix(h, ok) {
			return true
		}
	}
	return false
}

func fetchCover(ctx context.Context, raw, dst string) bool {
	if !coverAllowed(raw) {
		return false
	}
	urls := []string{raw}
	if big := strings.Replace(raw, "ab67616d00001e02", "ab67616d0000b273", 1); big != raw {
		urls = []string{big, raw} // 640 px вместо 300, если есть
	}
	for _, u := range urls {
		if data, err := spGet(ctx, u, 5<<20); err == nil && len(data) > 1000 {
			return os.WriteFile(dst, data, 0o600) == nil
		}
	}
	return false
}

// retag переписывает теги MP3 данными Spotify и вшивает обложку. При ошибке оставляет файл как есть.
func retag(ffmpeg, in, cover, out string, t spTrack) bool {
	args := []string{"-v", "error", "-y", "-i", in}
	if cover != "" {
		args = append(args, "-i", cover, "-map", "0:a", "-map", "1:0",
			"-metadata:s:v", "title=Album cover", "-metadata:s:v", "comment=Cover (front)", "-disposition:v", "attached_pic")
	} else {
		args = append(args, "-map", "0:a")
	}
	args = append(args, "-c", "copy", "-map_metadata", "-1", "-id3v2_version", "3",
		"-metadata", "title="+t.Title, "-metadata", "artist="+t.artist())
	if t.Album != "" {
		args = append(args, "-metadata", "album="+t.Album)
	}
	args = append(args, out)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, ffmpeg, args...).Run() == nil
}

// spotifyJob: треки готовятся по spotifyPar одновременно, а уходят в Telegram строго по порядку.
// Возвращает список того, что не вышло.
const spotifyPar = 2

type spResult struct {
	item *Item
	dir  string
	err  error
}

func (b *Bot) spotifyJob(ctx context.Context, chat, status int64, pr *Probe, dir string, kb *Keyboard) []string {
	n := len(pr.Spotify)
	tracks := append([]spTrack{}, pr.Spotify...)
	results := make([]chan spResult, n)
	for i := range results {
		results[i] = make(chan spResult, 1)
	}
	sem := make(chan struct{}, spotifyPar)
	single := n == 1
	go func() {
		for i := range tracks {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				for j := i; j < n; j++ {
					results[j] <- spResult{err: ctx.Err()}
				}
				return
			}
			go func(i int) {
				defer func() { <-sem }()
				var progress func(string)
				if single { // у одиночного трека показываем ход загрузки
					label := "🎵 " + escape(tracks[i].display())
					progress = func(p string) { b.tg.Edit(ctx, chat, status, label+" · "+escape(p), kb) }
				}
				it, d, err := b.spotifyPrepare(ctx, &tracks[i], filepath.Join(dir, fmt.Sprintf("t%03d", i)), progress)
				results[i] <- spResult{it, d, err}
			}(i)
		}
	}()

	var misses []string
	for i := range tracks {
		head := "🎵 "
		if !single {
			head = fmt.Sprintf("🎵 %d/%d: ", i+1, n)
		}
		b.tg.Edit(ctx, chat, status, head+escape(tracks[i].display())+T(ctx, " · качаю…", " · downloading…"), kb)
		r := <-results[i]
		if r.err == nil {
			r.err = b.sendOne(ctx, chat, *r.item)
		}
		if r.dir != "" {
			os.RemoveAll(r.dir)
		}
		if r.err != nil {
			var f *Failed
			if !errors.As(r.err, &f) && ctx.Err() == nil {
				log.Printf("spotify %s: %v", tracks[i].ID, r.err)
			}
			misses = append(misses, tracks[i].display())
		}
	}
	return misses
}

// spotifyPrepare: найти на YouTube, скачать MP3, прописать теги и обложку Spotify. Не отправляет.
// Папку dir возвращает - её удаляют после отправки.
func (b *Bot) spotifyPrepare(ctx context.Context, t *spTrack, dir string, progress func(string)) (*Item, string, error) {
	if !t.Full && t.Source == "spotify" {
		if e, err := fetchEmbed(ctx, "track", t.ID); err == nil {
			full := trackFromEntity(e)
			full.Album = t.Album
			*t = full
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	c, sure, ok := b.findTrack(ctx, *t)
	if !ok {
		return nil, dir, &Failed{"not found"}
	}
	if progress == nil {
		progress = func(string) {}
	}
	items, err := b.download(ctx, &Probe{URL: c.link()}, Choice{Mode: "mp3"}, dir, progress)
	if err != nil {
		return nil, dir, err
	}
	var it *Item
	for i := range items {
		if items[i].Kind == "audio" {
			it = &items[i]
			break
		}
	}
	if it == nil {
		return nil, dir, &Failed{"not downloaded"}
	}
	if t.Source == "text" { // написанное человеком - только запрос, подписываем найденным
		*t = metaFromCand(c, *t)
	}
	cover := filepath.Join(dir, "spotify-cover.jpg")
	if !fetchCover(ctx, t.Cover, cover) {
		cover = ""
	}
	out := filepath.Join(dir, safeName(t.display())+".mp3")
	if retag(b.cfg.FFmpeg, it.Path, cover, out, *t) {
		it.Path = out
	}
	it.Title, it.Performer = t.Title, t.artist()
	if cover != "" {
		if th := tgThumb(b.cfg.FFmpeg, cover); th != "" {
			it.Thumb = th
		}
	}
	switch {
	case !sure:
		it.Caption = T(ctx, "⚠️ Не уверен, что это тот трек. Нашёл: «", "⚠️ Not sure this is the right track. Found: «") + c.Title + "» (" + c.who() + ")"
		if c.Site == "soundcloud" {
			it.Caption += ", SoundCloud"
		}
	case c.Site == "soundcloud":
		it.Caption = T(ctx, "🎧 Взял с SoundCloud: на YouTube этого трека не нашлось.", "🎧 Taken from SoundCloud: this track is not on YouTube.")
	}
	if fileSize(it.Path) > b.cfg.Limit {
		return nil, dir, &Failed{"too large"}
	}
	return it, dir, nil
}

// junkTag - приписки в названиях видео, которые не часть названия трека.
var junkTag = regexp.MustCompile(`(?i)\s*[\(\[](?:[^\)\]]*?(?:official|video|audio|lyrics?|lyric video|visuali[sz]er|music video|mv|hd|hq|4k|клип|премьера|текст|караоке|оф\.? ?видео)[^\)\]]*)[\)\]]`)

// metaFromCand: исполнитель и название из найденного видео «Исполнитель - Название (Official Video)».
// Если так разобрать нельзя, название - заголовок видео без приписок, исполнитель - из запроса.
func metaFromCand(c ytCand, q spTrack) spTrack {
	title := strings.TrimSpace(junkTag.ReplaceAllString(c.Title, ""))
	title = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(title, "|"), "/"))
	out := q
	for _, sep := range []string{" - ", " \u2013 ", " \u2014 ", " | "} {
		if a, b, ok := strings.Cut(title, sep); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(b) != "" {
			if i := strings.Index(b, " | "); i > 0 { // «Название | Альбом 2020»
				b = b[:i]
			}
			out.Artists, out.Title = []string{strings.TrimSpace(a)}, strings.TrimSpace(b)
			return out
		}
	}
	if title != "" {
		out.Title = title
	}
	return out
}

// allWords: каждое слово запроса (от двух букв) есть в тексте.
func allWords(query, text string) bool {
	have := map[string]bool{}
	for _, w := range strings.Fields(norm(text)) {
		have[w] = true
	}
	n := 0
	for _, w := range strings.Fields(norm(query)) {
		if len([]rune(w)) < 2 {
			continue
		}
		if !have[w] {
			return false
		}
		n++
	}
	return n > 0
}
