package bot

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func TestInstaShortcode(t *testing.T) {
	cases := map[string]string{
		"https://www.instagram.com/p/BQ0eAlwhDrw/":         "BQ0eAlwhDrw",
		"https://instagram.com/reel/Cx_y-12345/?igsh=abc":  "Cx_y-12345",
		"https://www.instagram.com/someone/p/BQ0eAlwhDrw/": "BQ0eAlwhDrw",
		"https://www.instagram.com/stories/someone/123/":   "",
		"https://example.com/p/BQ0eAlwhDrw/":               "",
		"https://www.instagram.com/tv/BQ0eAlwhDrw":         "BQ0eAlwhDrw",
	}
	for in, want := range cases {
		if got := instaShortcode(in); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}

func embedPage(t *testing.T, media any) string {
	inner, _ := json.Marshal(map[string]any{"gql_data": map[string]any{"shortcode_media": media}})
	outer, _ := json.Marshal(string(inner))
	return `<script>{"contextJSON":` + string(outer) + `}</script>`
}

func TestParseInstaEmbedCarousel(t *testing.T) {
	page := embedPage(t, map[string]any{
		"is_video": false, "display_url": "https://x.cdninstagram.com/cover.jpg",
		"owner": map[string]any{"username": "kim"},
		"edge_sidecar_to_children": map[string]any{"edges": []any{
			map[string]any{"node": map[string]any{"is_video": false, "display_url": "https://x.cdninstagram.com/1.jpg",
				"dimensions": map[string]any{"width": 1080, "height": 1350}}},
			map[string]any{"node": map[string]any{"is_video": true, "display_url": "https://x.cdninstagram.com/2.jpg",
				"video_url": "https://x.cdninstagram.com/2.mp4"}},
		}},
	})
	ms, owner := parseInstaEmbed(page)
	if owner != "kim" || len(ms) != 2 || ms[0].URL != "https://x.cdninstagram.com/1.jpg" || ms[0].Width != 1080 ||
		!ms[1].Video || ms[1].URL != "https://x.cdninstagram.com/2.mp4" {
		t.Fatalf("got %+v %q", ms, owner)
	}
	if !hasPhoto(ms) {
		t.Fatal("hasPhoto")
	}
	pr := instaProbe("u", ms, owner, 10)
	if pr.Choices[0].Mode != "insta" || !strings.Contains(pr.Title, "@kim") {
		t.Fatalf("probe %+v", pr)
	}
}

func TestParseInstaEmbedSingleAndFallback(t *testing.T) {
	ms, _ := parseInstaEmbed(embedPage(t, map[string]any{"is_video": false, "display_url": "https://x.cdninstagram.com/a.jpg"}))
	if len(ms) != 1 || ms[0].Video {
		t.Fatalf("single: %+v", ms)
	}
	ms, _ = parseInstaEmbed(`<img class="EmbeddedMediaImage" alt="x" src="https://x.cdninstagram.com/b.jpg?a=1&amp;b=2">`)
	if len(ms) != 1 || ms[0].URL != "https://x.cdninstagram.com/b.jpg?a=1&b=2" {
		t.Fatalf("fallback: %+v", ms)
	}
	if ms, _ := parseInstaEmbed("<html></html>"); ms != nil {
		t.Fatal("empty page must give nothing")
	}
}

func TestInstaCDN(t *testing.T) {
	if !instaCDN("scontent-ssn1-1.cdninstagram.com") || instaCDN("cdninstagram.com.evil.io") {
		t.Fatal("instaCDN")
	}
}

// LIVE=1: настоящий пост (карусель из видео) и скачивание первой части.
func TestLiveInsta(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("LIVE=1")
	}
	ms, _, err := instaPost(context.Background(), "BQ0eAlwhDrw")
	if err != nil || len(ms) < 2 {
		t.Fatalf("%v %+v", err, ms)
	}
	// в этом посте только видео: фото проверяем по его обложке
	photo := igMedia{URL: "", Width: 720, Height: 720}
	if m := instaImg.FindStringSubmatch(mustPage(t)); m != nil {
		photo.URL = strings.ReplaceAll(m[1], "&amp;", "&")
	}
	dir := t.TempDir()
	items, err := instaDownload(context.Background(), &Probe{Insta: []igMedia{ms[0], photo}}, dir, func(string) {})
	if err != nil || len(items) != 2 || items[1].Kind != "photo" || fileSize(items[0].Path) < 10_000 || fileSize(items[1].Path) < 10_000 {
		t.Fatalf("%v %+v", err, items)
	}
}

func mustPage(t *testing.T) string {
	resp, err := instaGet(context.Background(), "https://www.instagram.com/p/BQ0eAlwhDrw/embed/captioned/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}
