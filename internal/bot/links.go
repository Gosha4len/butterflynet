package bot

// unwrap turns a search engine link (Yandex, Google, Bing, DuckDuckGo) into the real link inside it.
// People often copy a YouTube video from Yandex search: the link then points to Yandex,
// with the YouTube address in a parameter, or only on the Yandex preview page.

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ytIDRe   = regexp.MustCompile(`(?:youtube\.com/(?:watch\?(?:[^"'\s<>]*&)?v=|embed/|shorts/|live/)|youtu\.be/)([A-Za-z0-9_-]{11})`)
	anyURLRe = regexp.MustCompile(`https?://[^\s"'<>]+`)
)

func isSearchHost(host string) bool {
	host = strings.ToLower(strings.TrimPrefix(host, "www."))
	for _, h := range []string{"yandex.", "ya.ru", "google.", "bing.com", "duckduckgo.com"} {
		if strings.HasPrefix(host, h) || strings.Contains(host, "."+h) || host == strings.TrimSuffix(h, ".") {
			return true
		}
	}
	return false
}

// fromText finds a YouTube video in any text (a link, a decoded query, a page).
func youtubeIn(text string) string {
	for i := 0; i < 3; i++ { // the address may be encoded once or twice
		if m := ytIDRe.FindStringSubmatch(text); m != nil {
			return "https://www.youtube.com/watch?v=" + m[1]
		}
		dec, err := url.QueryUnescape(text)
		if err != nil || dec == text {
			break
		}
		text = dec
	}
	return ""
}

// unwrapQuery looks for a real address in the usual redirect parameters.
func unwrapQuery(u *url.URL) string {
	q := u.Query()
	for _, k := range []string{"url", "u", "q", "l", "redirect", "redirect_url", "target", "uddg", "src"} {
		v := q.Get(k)
		if v == "" {
			continue
		}
		if m := anyURLRe.FindString(v); m != "" {
			if p, err := url.Parse(m); err == nil && !isSearchHost(p.Host) {
				return m
			}
		}
	}
	return ""
}

// unwrap returns the link to download from. Links that are not from a search engine stay as they are.
func unwrap(ctx context.Context, link string) string {
	u, err := url.Parse(link)
	if err != nil || !isSearchHost(u.Host) {
		return link
	}
	if yt := youtubeIn(link); yt != "" {
		return yt
	}
	if real := unwrapQuery(u); real != "" {
		return real
	}
	// a Yandex video preview page: the address of the video is in the page itself
	if !strings.Contains(u.Host, "yandex") || !strings.Contains(u.Path, "/video/") {
		return link
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
	if err != nil {
		return link
	}
	req.Header.Set("Accept-Language", "ru,en;q=0.8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return link
	}
	defer resp.Body.Close()
	page, _ := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if yt := youtubeIn(string(page)); yt != "" {
		return yt
	}
	return link
}
