package bot

import (
	"context"
	"strings"
	"testing"
)

// Устройство страницы-плеера Spotify (поля как на open.spotify.com/embed/..., проверено 19.12.2026).
const embedTrack = `<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":
{"type":"track","name":"Never Gonna Give You Up","id":"4uLU6hMCjMI75M1A2tKUQC","title":"Never Gonna Give You Up",
"artists":[{"name":"Rick Astley"}],"duration":213560,
"visualIdentity":{"image":[{"url":"https://image-cdn-ak.spotifycdn.com/image/ab67616d00001e02aaa","maxWidth":300},
{"url":"https://image-cdn-ak.spotifycdn.com/image/ab67616d00004851aaa","maxWidth":64}]}}}}}}}</script></html>`

const embedAlbum = `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":
{"type":"album","name":"Fleet Foxes","subtitle":"Fleet Foxes","trackList":[
{"uri":"spotify:track:0u0eNjwir0yglxmAUornBE","title":"Sun It Rises","subtitle":"Fleet Foxes","duration":191493,"isPlayable":true},
{"uri":"spotify:track:3QVtICc8ViNOy4I5K14d8Z","title":"White Winter Hymnal","subtitle":"Fleet Foxes, Guest","duration":147000,"isPlayable":true},
{"uri":"spotify:local:xxx","title":"local","duration":1,"isPlayable":true},
{"uri":"spotify:track:1111111111111111111111","title":"Blocked","duration":1,"isPlayable":false}],
"visualIdentity":{"image":[{"url":"https://image-cdn-ak.spotifycdn.com/image/ab67616d00001e02bbb","maxWidth":300}]}}}}}}}</script>`

func TestParseEmbedTrack(t *testing.T) {
	e, err := parseEmbed([]byte(embedTrack))
	if err != nil {
		t.Fatal(err)
	}
	tr := trackFromEntity(e)
	if tr.Title != "Never Gonna Give You Up" || tr.artist() != "Rick Astley" || tr.DurMS != 213560 {
		t.Errorf("%+v", tr)
	}
	if !strings.HasSuffix(tr.Cover, "00001e02aaa") {
		t.Errorf("обложка - самая большая: %q", tr.Cover)
	}
	if tr.display() != "Rick Astley - Never Gonna Give You Up" {
		t.Errorf("%q", tr.display())
	}
}

func TestParseEmbedBad(t *testing.T) {
	if _, err := parseEmbed([]byte("<html>нет данных</html>")); err == nil {
		t.Error("ждали ошибку")
	}
}

func TestAlbumTracks(t *testing.T) {
	e, err := parseEmbed([]byte(embedAlbum))
	if err != nil {
		t.Fatal(err)
	}
	if e.Type != "album" || len(e.TrackList) != 4 || e.cover() == "" {
		t.Fatalf("%+v", e)
	}
}

func TestSpotifyRef(t *testing.T) {
	for in, want := range map[string]string{
		"https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC?si=abc":       "track 4uLU6hMCjMI75M1A2tKUQC",
		"https://open.spotify.com/intl-ru/album/6XzZ5pg9buAKNYg293KOQ8":      "album 6XzZ5pg9buAKNYg293KOQ8",
		"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M?si=1&pt=2": "playlist 37i9dQZF1DXcBWIGoYBM5M",
		"https://open.spotify.com/embed/track/4uLU6hMCjMI75M1A2tKUQC":        "track 4uLU6hMCjMI75M1A2tKUQC",
	} {
		k, id, err := spotifyRef(context.Background(), in)
		if err != nil || k+" "+id != want {
			t.Errorf("%s → %s %s %v", in, k, id, err)
		}
	}
	if _, _, err := spotifyRef(context.Background(), "https://open.spotify.com/artist/0gxyHStUsqpMadRV0Di1Qt"); err == nil {
		t.Error("исполнитель - не поддерживается, ждали ошибку")
	}
}

// Кандидаты - настоящий ответ поиска YouTube на Pi 19.12.2026.
func TestPick(t *testing.T) {
	tr := spTrack{Title: "Never Gonna Give You Up", Artists: []string{"Rick Astley"}, DurMS: 213560}
	cands := []ytCand{
		{ID: "dQw4w9WgXcQ", Title: "Rick Astley - Never Gonna Give You Up (Official Video) (4K Remaster)", Duration: 214, Channel: "Rick Astley"},
		{ID: "live1", Title: "Rick Astley - Never Gonna Give You Up (Live)", Duration: 214, Channel: "Rick Astley"},
		{ID: "-aIiQj79b6Q", Title: "Never Gonna Give You Up", Duration: 214, Channel: "Rick Astley - Topic"},
		{ID: "miLcaqq2Zpk", Title: "Rick Astley - Never Gonna Give You Up (HQ)", Duration: 216, Channel: "Funnyjunk"},
	}
	c, sure, ok := pick(tr, cands)
	if !ok || c.ID != "-aIiQj79b6Q" || !sure {
		t.Errorf("ждали дорожку Topic: %+v sure=%v", c, sure)
	}
}

func TestPickUnsure(t *testing.T) {
	tr := spTrack{Title: "Редкий трек", Artists: []string{"Никто"}, DurMS: 180000}
	c, sure, ok := pick(tr, []ytCand{{ID: "x", Title: "Совсем другое", Duration: 400, Channel: "Кто-то"}})
	if !ok || c.ID != "x" || sure {
		t.Errorf("ждали «не уверен»: %+v sure=%v", c, sure)
	}
	if _, _, ok := pick(tr, nil); ok {
		t.Error("пустой поиск должен давать ok=false")
	}
}

func TestBaseTitleAndNorm(t *testing.T) {
	if got := baseTitle("Song Name (feat. X) - Remastered 2011"); got != "song name" {
		t.Errorf("%q", got)
	}
	if norm("Привет, МИР!!  ok") != "привет мир ok" {
		t.Errorf("%q", norm("Привет, МИР!!  ok"))
	}
	if !hasWord("Track (Sped Up)", "sped up") || hasWord("Livelong", "live") {
		t.Error("hasWord")
	}
}

func TestSafeNameAndCover(t *testing.T) {
	if got := safeName(`../AC/DC - "Back: In"?`); strings.ContainsAny(got, `/\:?"`) || strings.HasPrefix(got, ".") {
		t.Errorf("%q", got)
	}
	if !coverAllowed("https://i.scdn.co/image/x") || !coverAllowed("https://image-cdn-ak.spotifycdn.com/image/x") {
		t.Error("обложки Spotify должны проходить")
	}
	for _, bad := range []string{"http://i.scdn.co/x", "https://evil.com/i.scdn.co", "https://scdn.co.evil.com/x", "file:///etc/passwd"} {
		if coverAllowed(bad) {
			t.Errorf("не должно пройти: %s", bad)
		}
	}
}
