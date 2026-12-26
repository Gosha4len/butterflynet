package bot

// Music links from Apple Music, Deezer and Yandex Music, and a plain "Artist - Title" text.
// Like Spotify: take the artist, title, length and cover from the service's open API,
// then find the same track on YouTube and SoundCloud at once and download the best match.
//
// Open APIs, no keys:
//
//	Apple Music  itunes.apple.com/lookup
//	Deezer       api.deezer.com
//	Yandex Music api.music.yandex.net (opens only in Russia and some CIS countries)

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

var musicClient = &http.Client{Timeout: 15 * time.Second}

var (
	appleRe     = regexp.MustCompile(`^/([a-z]{2})/(album|song|playlist)/[^/]*/?([^/?]+)`)
	deezerRe    = regexp.MustCompile(`/(track|album|playlist)/(\d+)`)
	yandexTrack = regexp.MustCompile(`/track/(\d+)`)
	yandexAlbum = regexp.MustCompile(`/album/(\d+)`)
	yandexList  = regexp.MustCompile(`/users/([^/]+)/playlists/(\d+)`)
)

// musicService says which music service a link belongs to ("" = none of ours).
func musicService(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	h := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	switch {
	case h == "music.apple.com" || h == "itunes.apple.com":
		return "apple"
	case h == "deezer.com" || strings.HasSuffix(h, ".deezer.com") || h == "deezer.page.link":
		return "deezer"
	case strings.HasPrefix(h, "music.yandex."):
		return "yandex"
	case h == "shazam.com" || strings.HasSuffix(h, ".shazam.com") || h == "shz.am":
		return "shazam"
	}
	return ""
}

func serviceName(ctx context.Context, s string) string {
	switch s {
	case "apple":
		return "Apple Music"
	case "deezer":
		return "Deezer"
	case "yandex":
		return T(ctx, "Яндекс Музыка", "Yandex Music")
	case "spotify":
		return "Spotify"
	case "shazam":
		return "Shazam"
	}
	return s
}

func getJSON(ctx context.Context, raw string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := musicClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return 200, json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// ---------- Apple Music ----------

type itunesItem struct {
	WrapperType    string `json:"wrapperType"`
	Kind           string `json:"kind"`
	TrackID        int64  `json:"trackId"`
	TrackName      string `json:"trackName"`
	ArtistName     string `json:"artistName"`
	CollectionName string `json:"collectionName"`
	TrackTimeMS    int    `json:"trackTimeMillis"`
	Artwork        string `json:"artworkUrl100"`
	TrackView      string `json:"trackViewUrl"`
}

func appleTracks(ctx context.Context, raw string, max int) (string, []spTrack, error) {
	u, _ := url.Parse(raw)
	m := appleRe.FindStringSubmatch(u.Path)
	if m == nil {
		return "", nil, &Failed{T(ctx, "Это ссылка Apple Music не на трек или альбом.", "This Apple Music link is not a track or album.")}
	}
	country, kind, id := m[1], m[2], m[3]
	if kind == "playlist" {
		return "", nil, &Failed{T(ctx, "Плейлисты Apple Music открыто не читаются. Пришли трек или альбом.", "Apple Music playlists cannot be read openly. Send a track or an album.")}
	}
	q := url.Values{"country": {country}}
	if i := u.Query().Get("i"); i != "" { // a track inside an album link
		q.Set("id", i)
	} else {
		q.Set("id", id)
		if kind == "album" {
			q.Set("entity", "song")
		}
	}
	var res struct {
		Results []itunesItem `json:"results"`
	}
	if _, err := getJSON(ctx, "https://itunes.apple.com/lookup?"+q.Encode(), &res); err != nil {
		return "", nil, err
	}
	var title string
	var tracks []spTrack
	for _, r := range res.Results {
		if r.WrapperType == "collection" {
			title = r.ArtistName + " · " + r.CollectionName
			continue
		}
		if r.Kind != "song" || r.TrackName == "" {
			continue
		}
		tracks = append(tracks, spTrack{
			ID: strconv.FormatInt(r.TrackID, 10), Title: r.TrackName, Artists: []string{r.ArtistName},
			DurMS: r.TrackTimeMS, Album: r.CollectionName, Full: true, Source: "apple", Page: raw,
			Cover: strings.Replace(r.Artwork, "100x100bb", "600x600bb", 1),
		})
		if len(tracks) >= max {
			break
		}
	}
	return title, tracks, nil
}

// ---------- Deezer ----------

type deezerTrack struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Duration int    `json:"duration"`
	Readable bool   `json:"readable"`
	Link     string `json:"link"`
	Artist   struct {
		Name string `json:"name"`
	} `json:"artist"`
	Album struct {
		Title    string `json:"title"`
		CoverBig string `json:"cover_big"`
	} `json:"album"`
}

func (d deezerTrack) track(album, cover string) spTrack {
	if d.Album.Title != "" {
		album = d.Album.Title
	}
	if d.Album.CoverBig != "" {
		cover = d.Album.CoverBig
	}
	return spTrack{ID: strconv.FormatInt(d.ID, 10), Title: d.Title, Artists: []string{d.Artist.Name},
		DurMS: d.Duration * 1000, Album: album, Cover: cover, Full: true, Source: "deezer", Page: d.Link}
}

func deezerTracks(ctx context.Context, raw string, max int) (string, []spTrack, error) {
	if strings.Contains(raw, "page.link") || strings.Contains(raw, "link.deezer.com") {
		if real, err := followRedirect(ctx, raw, "deezer.com"); err == nil {
			raw = real
		}
	}
	m := deezerRe.FindStringSubmatch(raw)
	if m == nil {
		return "", nil, &Failed{T(ctx, "Это ссылка Deezer не на трек, альбом или плейлист.", "This Deezer link is not a track, album or playlist.")}
	}
	kind, id := m[1], m[2]
	if kind == "track" {
		var d deezerTrack
		if _, err := getJSON(ctx, "https://api.deezer.com/track/"+id, &d); err != nil || d.Title == "" {
			return "", nil, fmt.Errorf("deezer: %v", err)
		}
		return "", []spTrack{d.track("", "")}, nil
	}
	var res struct {
		Title    string `json:"title"`
		CoverBig string `json:"cover_big"`
		Picture  string `json:"picture_big"`
		Artist   struct {
			Name string `json:"name"`
		} `json:"artist"`
		Tracks struct {
			Data []deezerTrack `json:"data"`
		} `json:"tracks"`
	}
	if _, err := getJSON(ctx, "https://api.deezer.com/"+kind+"/"+id, &res); err != nil {
		return "", nil, fmt.Errorf("deezer: %v", err)
	}
	cover := firstNonEmpty(res.CoverBig, res.Picture)
	album := ""
	if kind == "album" {
		album = res.Title
	}
	var tracks []spTrack
	for _, d := range res.Tracks.Data {
		tracks = append(tracks, d.track(album, cover))
		if len(tracks) >= max {
			break
		}
	}
	title := res.Title
	if res.Artist.Name != "" {
		title = res.Artist.Name + " · " + title
	}
	return title, tracks, nil
}

func followRedirect(ctx context.Context, raw, wantHost string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return "", err
	}
	resp, err := musicClient.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if !strings.Contains(resp.Request.URL.Host, wantHost) {
		return "", errors.New("redirect went elsewhere")
	}
	return resp.Request.URL.String(), nil
}

// ---------- Yandex Music ----------

type yandexTrackJSON struct {
	ID         json.Number `json:"id"`
	Title      string      `json:"title"`
	Version    string      `json:"version"`
	DurationMS int         `json:"durationMs"`
	Available  *bool       `json:"available"`
	CoverURI   string      `json:"coverUri"`
	Artists    []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Albums []struct {
		ID    json.Number `json:"id"`
		Title string      `json:"title"`
	} `json:"albums"`
}

func (y yandexTrackJSON) track(album string) spTrack {
	t := spTrack{ID: y.ID.String(), Title: y.Title, DurMS: y.DurationMS, Album: album, Full: true, Source: "yandex"}
	if y.Version != "" {
		t.Title += " (" + y.Version + ")"
	}
	for _, a := range y.Artists {
		t.Artists = append(t.Artists, a.Name)
	}
	if album == "" && len(y.Albums) > 0 {
		t.Album = y.Albums[0].Title
	}
	if y.CoverURI != "" {
		t.Cover = "https://" + strings.Replace(y.CoverURI, "%%", "600x600", 1)
	}
	if len(y.Albums) > 0 {
		t.Page = "https://music.yandex.ru/album/" + y.Albums[0].ID.String() + "/track/" + t.ID
	}
	return t
}

func yandexTracks(ctx context.Context, raw string, max int) (string, []spTrack, error) {
	blocked := func(code int) error {
		if code == 451 || code == 403 {
			return &Failed{T(ctx, "Яндекс Музыка не открывается из страны, где стоит этот компьютер (она работает в России и некоторых странах СНГ).\nПришли название текстом, например «Исполнитель - Трек», и я найду его на YouTube или SoundCloud.",
				"Yandex Music does not open from the country this computer is in (it works in Russia and some CIS countries).\nSend the name as text, like \"Artist - Title\", and I will find it on YouTube or SoundCloud.")}
		}
		return nil
	}
	api := "https://api.music.yandex.net"
	switch {
	case yandexTrack.MatchString(raw):
		id := yandexTrack.FindStringSubmatch(raw)[1]
		var res struct {
			Result []yandexTrackJSON `json:"result"`
		}
		code, err := getJSON(ctx, api+"/tracks/"+id, &res)
		if e := blocked(code); e != nil {
			return "", nil, e
		}
		if err != nil || len(res.Result) == 0 {
			return "", nil, fmt.Errorf("yandex: %v", err)
		}
		return "", []spTrack{res.Result[0].track("")}, nil
	case yandexAlbum.MatchString(raw):
		id := yandexAlbum.FindStringSubmatch(raw)[1]
		var res struct {
			Result struct {
				Title   string                  `json:"title"`
				Volumes [][]yandexTrackJSON     `json:"volumes"`
				Artists []struct{ Name string } `json:"artists"`
			} `json:"result"`
		}
		code, err := getJSON(ctx, api+"/albums/"+id+"/with-tracks", &res)
		if e := blocked(code); e != nil {
			return "", nil, e
		}
		if err != nil {
			return "", nil, fmt.Errorf("yandex: %v", err)
		}
		var tracks []spTrack
		for _, vol := range res.Result.Volumes {
			for _, y := range vol {
				if len(tracks) < max {
					tracks = append(tracks, y.track(res.Result.Title))
				}
			}
		}
		title := res.Result.Title
		if len(res.Result.Artists) > 0 {
			title = res.Result.Artists[0].Name + " · " + title
		}
		return title, tracks, nil
	case yandexList.MatchString(raw):
		m := yandexList.FindStringSubmatch(raw)
		var res struct {
			Result struct {
				Title  string `json:"title"`
				Tracks []struct {
					Track yandexTrackJSON `json:"track"`
				} `json:"tracks"`
			} `json:"result"`
		}
		code, err := getJSON(ctx, api+"/users/"+url.PathEscape(m[1])+"/playlists/"+m[2], &res)
		if e := blocked(code); e != nil {
			return "", nil, e
		}
		if err != nil {
			return "", nil, fmt.Errorf("yandex: %v", err)
		}
		var tracks []spTrack
		for _, t := range res.Result.Tracks {
			if len(tracks) < max && t.Track.Title != "" {
				tracks = append(tracks, t.Track.track(""))
			}
		}
		return res.Result.Title, tracks, nil
	}
	return "", nil, &Failed{T(ctx, "Это ссылка Яндекс Музыки не на трек, альбом или плейлист.", "This Yandex Music link is not a track, album or playlist.")}
}

// ---------- Shazam ----------
// Shazam pages are closed to programs, so the page itself is never read:
//   - the text the Shazam app shares ("I used Shazam to discover Believer by Imagine Dragons.") has the title and the artist;
//   - in shazam.com/song/<number>/... links the number is the Apple Music ID, and Apple has an open API;
//   - old shazam.com/track/<number>/<title> links give at least the title.

var (
	shazamSong  = regexp.MustCompile(`/song/(\d+)`)
	shazamTrack = regexp.MustCompile(`/track/\d+/([^/?#]+)`)
	shazamShare = regexp.MustCompile(`(?i)discover (.+?) by (.+?)\.?\s+https?://`)
)

// shazamFromText reads the text the Shazam app adds when you share a track.
func shazamFromText(text string) (spTrack, bool) {
	if m := shazamShare.FindStringSubmatch(text); m != nil {
		return spTrack{Title: strings.TrimSpace(m[1]), Artists: []string{strings.TrimSpace(m[2])}, Full: true, Source: "shazam"}, true
	}
	return spTrack{}, false
}

func shazamTracks(ctx context.Context, raw string) ([]spTrack, error) {
	if strings.Contains(raw, "shz.am") {
		if real, err := followRedirect(ctx, raw, "shazam.com"); err == nil {
			raw = real
		}
	}
	if m := shazamSong.FindStringSubmatch(raw); m != nil {
		var res struct {
			Results []itunesItem `json:"results"`
		}
		if _, err := getJSON(ctx, "https://itunes.apple.com/lookup?id="+m[1], &res); err == nil {
			for _, r := range res.Results {
				if r.Kind == "song" && r.TrackName != "" {
					return []spTrack{{ID: m[1], Title: r.TrackName, Artists: []string{r.ArtistName}, DurMS: r.TrackTimeMS,
						Album: r.CollectionName, Cover: strings.Replace(r.Artwork, "100x100bb", "600x600bb", 1),
						Full: true, Source: "shazam", Page: raw}}, nil
				}
			}
		}
	}
	if m := shazamTrack.FindStringSubmatch(raw); m != nil {
		if title, err := url.PathUnescape(m[1]); err == nil {
			if t, ok := textQuery(strings.ReplaceAll(title, "-", " ")); ok {
				t.Source, t.Page = "shazam", raw
				return []spTrack{t}, nil
			}
		}
	}
	return nil, &Failed{T(ctx, "Из этой ссылки Шазама не вышло понять трек. Поделись треком из приложения Шазам целиком (с текстом) или пришли название.",
		"Could not tell the track from this Shazam link. Share the track from the Shazam app with its text, or send the name.")}
}

// ---------- one entry for all music links and plain text ----------

func (b *Bot) probeMusic(ctx context.Context, link, service string) (*Probe, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var title string
	var tracks []spTrack
	var err error
	switch service {
	case "apple":
		title, tracks, err = appleTracks(ctx, link, b.cfg.SpotifyMax)
	case "deezer":
		title, tracks, err = deezerTracks(ctx, link, b.cfg.SpotifyMax)
	case "yandex":
		title, tracks, err = yandexTracks(ctx, link, b.cfg.SpotifyMax)
	case "shazam":
		tracks, err = shazamTracks(ctx, link)
	}
	if err != nil {
		var f *Failed
		if errors.As(err, &f) {
			return nil, err
		}
		return nil, &Failed{fmt.Sprintf(T(ctx, "%s не отдал данные по ссылке (%v).", "%s gave no data for the link (%v)."), serviceName(ctx, service), err)}
	}
	return musicProbe(ctx, link, title, tracks)
}

func musicProbe(ctx context.Context, link, title string, tracks []spTrack) (*Probe, error) {
	if len(tracks) == 0 {
		return nil, &Failed{T(ctx, "Здесь не нашлось треков.", "No tracks here.")}
	}
	choice := Choice{Label: "🎵 MP3 320", Mode: "spotify"}
	if len(tracks) == 1 {
		return &Probe{URL: link, Title: tracks[0].display(), Choices: []Choice{choice}, Spotify: tracks}, nil
	}
	choice.Label = fmt.Sprintf(T(ctx, "📥 Все треки (%d), MP3 320", "📥 All tracks (%d), MP3 320"), len(tracks))
	return &Probe{URL: link, Title: title, Choices: []Choice{choice}, Spotify: tracks, Confirm: true}, nil
}

// textQuery turns a message without a link into a track to look for: "Artist - Title" or just words.
func textQuery(text string) (spTrack, bool) {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) < 3 || len(r) > 150 || strings.HasPrefix(text, "/") {
		return spTrack{}, false
	}
	letters := 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters < 2 {
		return spTrack{}, false
	}
	t := spTrack{Full: true, Source: "text"}
	for _, sep := range []string{" - ", " \u2013 ", " \u2014 ", " | "} {
		if a, b, ok := strings.Cut(text, sep); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(b) != "" {
			t.Artists = []string{strings.TrimSpace(a)}
			t.Title = strings.TrimSpace(b)
			return t, true
		}
	}
	t.Title = text
	return t, true
}

// ---------- поиск по названию в каталогах ----------

// catalogTrack: человек написал название («Скриптонит положение»). Сначала спрашиваем каталоги
// Deezer и Apple, что это за песня: оттуда точные исполнитель, название, длительность и обложка.
// По длительности потом отличаем студийный трек от выступления. Берём ответ, только если в нём
// есть все слова запроса и нет ремикса или кавера, которых не просили; иначе ищем как раньше.
func catalogTrack(ctx context.Context, raw string, q spTrack) spTrack {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	type res struct {
		i      int
		tracks []spTrack
	}
	ch := make(chan res, 2)
	go func() {
		var d struct {
			Data []deezerTrack `json:"data"`
		}
		getJSON(ctx, "https://api.deezer.com/search?"+url.Values{"q": {raw}, "limit": {"5"}}.Encode(), &d)
		var out []spTrack
		for _, t := range d.Data {
			if t.Readable || t.ID != 0 {
				out = append(out, t.track("", ""))
			}
		}
		ch <- res{0, out}
	}()
	go func() {
		var a struct {
			Results []itunesItem `json:"results"`
		}
		getJSON(ctx, "https://itunes.apple.com/search?"+url.Values{"term": {raw}, "entity": {"song"}, "limit": {"5"}}.Encode(), &a)
		var out []spTrack
		for _, r := range a.Results {
			if r.TrackName == "" {
				continue
			}
			out = append(out, spTrack{
				ID: strconv.FormatInt(r.TrackID, 10), Title: r.TrackName, Artists: []string{r.ArtistName},
				DurMS: r.TrackTimeMS, Album: r.CollectionName, Full: true, Source: "apple", Page: r.TrackView,
				Cover: strings.Replace(r.Artwork, "100x100bb", "600x600bb", 1),
			})
		}
		ch <- res{1, out}
	}()
	lists := make([][]spTrack, 2)
	for range 2 {
		r := <-ch
		lists[r.i] = r.tracks
	}
	for _, list := range lists { // Deezer первым, потом Apple
		for _, t := range list {
			if catalogMatch(raw, t) {
				return t
			}
		}
	}
	return q
}

// catalogMatch: в найденном есть все слова запроса, и нет приписок (remix, live…), которых не было в запросе.
func catalogMatch(raw string, t spTrack) bool {
	if t.Title == "" || !allWords(raw, t.artist()+" "+t.Title) {
		return false
	}
	for _, w := range badWords {
		if hasWord(t.Title, w) && !hasWord(raw, w) {
			return false
		}
	}
	return true
}

// textProbe: человек написал слова без ссылки. Это может быть песня, а может мем или ролик,
// бот этого не знает, поэтому не гадает, а показывает варианты: песню из каталога (если нашлась)
// и первые видео с YouTube. Выбранное видео дальше идёт как обычная ссылка: качество или MP3.
func (b *Bot) textProbe(ctx context.Context, raw string, q spTrack) *Probe {
	var song spTrack
	var cands []ytCand
	done := make(chan struct{})
	go func() {
		song = catalogTrack(ctx, raw, q)
		close(done)
	}()
	for try := 0; try < 2 && len(cands) == 0; try++ { // YouTube иногда отвечает пустым списком
		cands, _ = b.siteSearchRange(ctx, fmt.Sprintf("ytsearch%d:", firstPage), "youtube", raw, 1, firstPage)
	}
	<-done
	pr := &Probe{Title: "🔍 " + raw, Confirm: true, Cols: 1, Ask: T(ctx, "Что из этого?", "Which one?"), Query: raw}
	pr.Search = &pages{list: []*Probe{pr}}
	if song.Source != "text" { // каталог узнал песню
		pr.Spotify = []spTrack{song}
		pr.Choices = append(pr.Choices, Choice{
			Label: "🎵 " + truncRunes(song.display(), 40) + clock(float64(song.DurMS)/1000) + " · MP3",
			Mode:  "spotify",
		})
	}
	for _, c := range cands {
		if c.ID == "" || len(pr.Choices) >= 6 {
			continue
		}
		pr.Choices = append(pr.Choices, Choice{
			Label: "▶️ " + truncRunes(c.Title, 40) + clock(c.Duration),
			Mode:  "pick", Fmt: c.link(),
		})
	}
	if len(pr.Choices) == 0 {
		return nil
	}
	if len(pr.Spotify) == 0 { // без песни первая кнопка не выделяется отдельной строкой
		pr.Cols = 0
		pr.OneCol = true
	}
	return pr
}

const (
	firstPage = 5 // видео YouTube на первой странице (там ещё песня из каталога)
	morePage  = 6 // видео на следующих страницах
	maxPages  = 7 // дальше YouTube отдаёт уже мусор
)

// pages: страницы одного поиска. YouTube на один и тот же запрос отвечает по-разному
// (то пусто, то в другом порядке), поэтому на «Ещё» берём сразу весь запас и листаем его.
type pages struct {
	mu      sync.Mutex
	list    []*Probe
	pool    []ytCand // видео для страниц 1+, без тех, что уже на первой
	fetched bool
	end     int // номер первой пустой страницы (0, пока не знаем)
}

func (s *pages) get(n int) *Probe {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n < len(s.list) {
		return s.list[n]
	}
	return nil
}

func (s *pages) put(n int, pr *Probe) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.list) <= n {
		s.list = append(s.list, nil)
	}
	s.list[n] = pr
}

func (s *pages) hasNext(n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetched && n*morePage >= len(s.pool) {
		return false
	}
	return n+1 < maxPages && (s.end == 0 || n+1 < s.end)
}

func (s *pages) setEnd(n int) {
	s.mu.Lock()
	s.end = n
	s.mu.Unlock()
}

// fill один раз забирает запас видео для всех следующих страниц.
func (b *Bot) fill(ctx context.Context, first *Probe) []ytCand {
	s := first.Search
	s.mu.Lock()
	done, pool := s.fetched, s.pool
	s.mu.Unlock()
	if done {
		return pool
	}
	total := firstPage + (maxPages-1)*morePage
	var cands []ytCand
	for try := 0; try < 2 && len(cands) == 0; try++ { // YouTube иногда отвечает пустым списком
		cands, _ = b.siteSearchRange(ctx, fmt.Sprintf("ytsearch%d:", total), "youtube", first.Query, 1, total)
	}
	shown := map[string]bool{}
	for _, c := range first.Choices {
		shown[c.Fmt] = true
	}
	pool = nil
	for _, c := range cands {
		if c.ID != "" && !shown[c.link()] {
			shown[c.link()] = true
			pool = append(pool, c)
		}
	}
	s.mu.Lock()
	if len(cands) > 0 { // пустой ответ не запоминаем: следующее нажатие попробует снова
		s.pool, s.fetched = pool, true
	}
	s.mu.Unlock()
	return pool
}

// pageProbe: страница n поиска (n >= 1). Уже открытую берёт из памяти. nil, если дальше пусто.
func (b *Bot) pageProbe(ctx context.Context, first *Probe, n int) *Probe {
	if pr := first.Search.get(n); pr != nil {
		return pr
	}
	pool := b.fill(ctx, first)
	from := (n - 1) * morePage
	if n < 1 || from >= len(pool) {
		first.Search.setEnd(n)
		return nil
	}
	pr := &Probe{Title: first.Title, Confirm: true, OneCol: true, Ask: T(ctx, "Что из этого?", "Which one?"),
		Query: first.Query, Page: n, Search: first.Search}
	for _, c := range pool[from:min(from+morePage, len(pool))] {
		pr.Choices = append(pr.Choices, Choice{
			Label: "▶️ " + truncRunes(c.Title, 40) + clock(c.Duration),
			Mode:  "pick", Fmt: c.link(),
		})
	}
	first.Search.put(n, pr)
	return pr
}

// tiktokSearch: ссылка на поиск в ТикТоке. Сам бот там не ищет: ТикТок пускает в поиск
// только вошедших, а человек в своём приложении уже вошёл.
func tiktokSearch(q string) string {
	return "https://www.tiktok.com/search?q=" + url.QueryEscape(q)
}

// clock: « · 3:14» или пусто.
func clock(sec float64) string {
	if sec <= 0 {
		return ""
	}
	s := int(sec + 0.5)
	if s >= 3600 {
		return fmt.Sprintf(" · %d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf(" · %d:%02d", s/60, s%60)
}
