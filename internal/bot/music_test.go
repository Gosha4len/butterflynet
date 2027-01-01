package bot

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestMusicService(t *testing.T) {
	cases := map[string]string{
		"https://music.apple.com/us/album/believer/1411625594?i=1411628233": "apple",
		"https://www.deezer.com/en/track/528330441":                         "deezer",
		"https://deezer.page.link/abc":                                      "deezer",
		"https://music.yandex.ru/album/5568718/track/33311009":              "yandex",
		"https://music.yandex.com/track/33311009":                           "yandex",
		"https://www.shazam.com/song/1411628233/believer":                   "shazam",
		"https://shz.am/t337400441":                                         "shazam",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                       "",
		"https://yandex.ru/video/preview/1":                                 "",
	}
	for u, want := range cases {
		if got := musicService(u); got != want {
			t.Errorf("%s: %q, want %q", u, got, want)
		}
	}
}

func TestTextQuery(t *testing.T) {
	tr, ok := textQuery("Скриптонит - Положение")
	if !ok || tr.Title != "Положение" || len(tr.Artists) != 1 || tr.Artists[0] != "Скриптонит" {
		t.Fatalf("%+v %v", tr, ok)
	}
	tr, ok = textQuery("Imagine Dragons \u2014 Believer")
	if !ok || tr.Title != "Believer" {
		t.Fatalf("a long dash between artist and title must work too: %+v", tr)
	}
	if tr, ok := textQuery("believer imagine dragons"); !ok || tr.Title == "" || len(tr.Artists) != 0 {
		t.Fatalf("plain words: %+v", tr)
	}
	for _, bad := range []string{"", "ok", "/start", "12345", "!!!"} {
		if _, ok := textQuery(bad); ok {
			t.Errorf("%q must not start a search", bad)
		}
	}
}

func TestShazamShareText(t *testing.T) {
	text := "I used Shazam to discover Believer by Imagine Dragons. https://www.shazam.com/song/1411628233/believer"
	tr, ok := shazamFromText(text)
	if !ok || tr.Title != "Believer" || tr.Artists[0] != "Imagine Dragons" {
		t.Fatalf("%+v %v", tr, ok)
	}
}

func TestTextSearchScore(t *testing.T) {
	tr := spTrack{Title: "Положение", Artists: []string{"Скриптонит"}}
	good := ytCand{ID: "a", Title: "Скриптонит - Положение", Duration: 200, Site: "youtube"}
	cover := ytCand{ID: "b", Title: "Положение (cover)", Duration: 200, Site: "youtube"}
	sc := ytCand{ID: "c", Title: "Положение", Uploader: "Скриптонит", Duration: 200, Site: "soundcloud", URL: "https://soundcloud.com/x/y"}
	c, sure, ok := pick(tr, []ytCand{cover, sc, good})
	if !ok || c.ID != "a" || !sure {
		t.Fatalf("YouTube with the artist must win: %+v sure=%v", c, sure)
	}
	c, _, _ = pick(tr, []ytCand{cover, sc})
	if c.ID != "c" || c.link() != "https://soundcloud.com/x/y" {
		t.Fatalf("SoundCloud must beat a cover: %+v", c)
	}
}

// Real SoundCloud answer on the Pi, 19.12.2026: official tracks are 30-second clips.
func TestSoundCloudPreviewSkipped(t *testing.T) {
	tr := spTrack{Title: "Believer", Artists: []string{"Imagine Dragons"}}
	clip := ytCand{ID: "555584253", Title: "Believer (feat. Lil Wayne)", Duration: 30, Uploader: "Imagine Dragons", Site: "soundcloud", URL: "u1"}
	full := ytCand{ID: "1007678971", Title: "Imagine Dragons - Believer", Duration: 199.2, Uploader: "Evolution", Site: "soundcloud", URL: "u2"}
	c, _, ok := pick(tr, []ytCand{clip, full})
	if !ok || c.ID != full.ID {
		t.Fatalf("a 30-second clip must never be picked: %+v", c)
	}
	if _, _, ok := pick(tr, []ytCand{clip}); ok {
		t.Fatal("only a clip = nothing found")
	}
}

// LIVE=1 go test -run Live ./internal/bot - asks the real Apple and Deezer APIs.
func TestLiveMusicAPIs(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip()
	}
	ctx := context.Background()
	_, tr, err := appleTracks(ctx, "https://music.apple.com/us/album/believer/1411625594?i=1411628233", 50)
	if err != nil || len(tr) != 1 {
		t.Fatalf("apple track: %v %+v", err, tr)
	}
	t.Logf("apple: %s, %d ms, cover %v", tr[0].display(), tr[0].DurMS, coverAllowed(tr[0].Cover))
	title, tr, err := appleTracks(ctx, "https://music.apple.com/us/album/evolve/1411625594", 50)
	if err != nil || len(tr) < 5 {
		t.Fatalf("apple album: %v %d", err, len(tr))
	}
	t.Logf("apple album: %s, %d tracks", title, len(tr))
	_, tr, err = deezerTracks(ctx, "https://www.deezer.com/en/track/528330441", 50)
	if err != nil || len(tr) != 1 {
		t.Fatalf("deezer: %v", err)
	}
	t.Logf("deezer: %s, %d ms, cover %v", tr[0].display(), tr[0].DurMS, coverAllowed(tr[0].Cover))
	title, tr, err = deezerTracks(ctx, "https://www.deezer.com/en/album/68346981", 50)
	if err != nil || len(tr) < 5 {
		t.Fatalf("deezer album: %v %d", err, len(tr))
	}
	t.Logf("deezer album: %s, %d tracks", title, len(tr))
	tr, err = shazamTracks(ctx, "https://www.shazam.com/song/1411628233/believer")
	if err != nil || len(tr) != 1 {
		t.Fatalf("shazam: %v", err)
	}
	t.Logf("shazam via Apple: %s", tr[0].display())
	_, _, err = yandexTracks(ctx, "https://music.yandex.ru/album/5568718/track/33311009", 50)
	t.Logf("yandex from here: %v", err)
}

func TestNoWatermark(t *testing.T) {
	fs := []ytFormat{
		{FormatID: "download", Width: 1080, Height: 1920, VCodec: "h264", TBR: 9000, Note: "watermarked"},
		{FormatID: "play", Width: 720, Height: 1280, VCodec: "h264", TBR: 2000},
	}
	for _, c := range videoChoices(fs, 1080, 0) {
		if strings.Contains(c.Fmt, "download") {
			t.Fatalf("watermarked format chosen: %+v", c)
		}
	}
	if got := noMark("bv*+ba"); got != "bv*[format_note!*=?watermark]+ba" {
		t.Fatalf("noMark: %s", got)
	}
}

func TestMetaFromCand(t *testing.T) {
	q, _ := textQuery("Скриптонит положение")
	cases := map[string][2]string{
		"Скриптонит - Положение":                             {"Скриптонит", "Положение"},
		"Скриптонит - Положение (Official Video)":            {"Скриптонит", "Положение"},
		"Скриптонит \u2014 Положение [Lyrics] | Альбом 2017": {"Скриптонит", "Положение"},
		"Скриптонит – Положение (клип 2017)":                 {"Скриптонит", "Положение"},
		"Положение": {"", "Положение"},
	}
	for in, want := range cases {
		got := metaFromCand(ytCand{Title: in}, q)
		if got.artist() != want[0] || got.Title != want[1] {
			t.Errorf("%q: got %q / %q", in, got.artist(), got.Title)
		}
	}
	// часть названия в скобках, не приписка, остаётся
	if got := metaFromCand(ytCand{Title: "Artist - Song (feat. Someone)"}, q); got.Title != "Song (feat. Someone)" {
		t.Errorf("feat: %q", got.Title)
	}
}

func TestTextSearchWithoutDash(t *testing.T) {
	q, _ := textQuery("Скриптонит положение")
	if _, sure := score(q, ytCand{Title: "Скриптонит - Положение", Channel: "Кто-то неизвестный )", Duration: 200}); !sure {
		t.Fatal("all words found: must be sure")
	}
	if _, sure := score(q, ytCand{Title: "Скриптонит - Вечеринка", Channel: "Скриптонит", Duration: 200}); sure {
		t.Fatal("a different song must not be sure")
	}
}

func TestCatalogMatch(t *testing.T) {
	raw := "Скриптонит положение"
	if !catalogMatch(raw, spTrack{Title: "Положение", Artists: []string{"Скриптонит"}}) {
		t.Fatal("exact")
	}
	if catalogMatch(raw, spTrack{Title: "Положение", Artists: []string{"DIOR & samo"}}) {
		t.Fatal("other artist")
	}
	if catalogMatch(raw, spTrack{Title: "Polozhenie (Izzamuzzic Remix)", Artists: []string{"Скриптонит"}}) {
		t.Fatal("remix not asked")
	}
	if !catalogMatch("Love options bestie", spTrack{Title: "Love Options", Artists: []string{"BESTie"}}) {
		t.Fatal("bestie")
	}
}

// LIVE=1: настоящие каталоги на запросах из жизни.
func TestLiveCatalog(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("LIVE=1")
	}
	for raw, want := range map[string]string{"Скриптонит положение": "Скриптонит - Положение", "Love options bestie": "BESTie - Love Options"} {
		q, _ := textQuery(raw)
		got := catalogTrack(context.Background(), raw, q)
		if got.display() != want || got.DurMS == 0 || got.Cover == "" {
			t.Errorf("%s: got %q (%s, %d ms, cover %v)", raw, got.display(), got.Source, got.DurMS, got.Cover != "")
		}
	}
}

func TestInstrumentalSkipped(t *testing.T) {
	raw := "Love options bestie"
	if catalogMatch(raw, spTrack{Title: "Love Options (inst)", Artists: []string{"BESTie"}}) {
		t.Fatal("inst must be skipped")
	}
	q := spTrack{Title: "Love Options", Artists: []string{"BESTie"}, DurMS: 194067, Full: true, Source: "apple"}
	s1, _ := score(q, ytCand{Title: "BESTie - Love Options", Channel: "BESTie - Topic", Duration: 194})
	s2, _ := score(q, ytCand{Title: "BESTie - Love Options (Inst.)", Channel: "BESTie - Topic", Duration: 192})
	s3, _ := score(q, ytCand{Title: "BESTie 베스티 - 연애의 조건 MR", Channel: "fan", Duration: 193})
	if s1 >= s2 || s1 >= s3 {
		t.Fatalf("original must win: %v %v %v", s1, s2, s3)
	}
}

func TestArtistWordNotPenalized(t *testing.T) {
	q := spTrack{Title: "After Dark", Artists: []string{"Mr.Kitty"}, DurMS: 257000, Full: true}
	_, sure := score(q, ytCand{Title: "Mr.Kitty - After Dark", Channel: "Mr.Kitty - Topic", Duration: 257})
	if !sure {
		t.Fatal("must be sure")
	}
	s1, _ := score(q, ytCand{Title: "Mr.Kitty - After Dark", Channel: "Mr.Kitty - Topic", Duration: 257})
	if s1 > 10 {
		t.Fatalf("artist word penalized: %v", s1)
	}
}

// YTDLP=<путь к yt-dlp> Q=<запрос>: какие варианты покажет бот.
func TestLiveTextProbe(t *testing.T) {
	yt, q := os.Getenv("YTDLP"), os.Getenv("Q")
	if yt == "" || q == "" {
		t.Skip("YTDLP, Q")
	}
	b := &Bot{cfg: &Config{YtDlp: yt}}
	tq, _ := textQuery(q)
	pr := b.textProbe(context.Background(), q, tq)
	if pr == nil {
		t.Fatal("nothing")
	}
	for _, c := range pr.Choices {
		t.Logf("%s  [%s]", c.Label, c.Mode)
	}
	seen := map[string]bool{}
	for _, c := range pr.Choices {
		seen[c.Fmt] = true
	}
	for n := 1; n <= 3; n++ { // листание: страницы не повторяют друг друга
		np := b.pageProbe(context.Background(), pr, n)
		if np == nil {
			t.Fatalf("page %d empty", n)
		}
		for _, c := range np.Choices {
			if c.Fmt != "" && seen[c.Fmt] {
				t.Fatalf("page %d repeats %s", n, c.Label)
			}
			seen[c.Fmt] = true
			t.Logf("p%d %s", n, c.Label)
		}
	}
	if b.pageProbe(context.Background(), pr, 1) != pr.Search.get(1) {
		t.Fatal("page 1 must come from memory")
	}
}
