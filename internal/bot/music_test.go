package bot

import (
	"context"
	"os"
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
