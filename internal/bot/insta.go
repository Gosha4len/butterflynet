package bot

// Instagram: фото и карусели. yt-dlp берёт из Инсты только видео: пост из одних фото у него
// заканчивается ошибкой, а в каруселях фото он молча пропускает. Поэтому пост читаем сами
// со страницы для вставки на сайты (/p/<код>/embed/captioned/): она открывается без входа
// и отдаёт все части поста с прямыми ссылками на фото и видео.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const instaUA = "butterflynet"

var (
	instaClient = &http.Client{} // сроки задаёт ctx: страница 20 с, файлы - общий срок скачивания
	instaCode   = regexp.MustCompile(`^/(?:[^/]+/)?(?:p|reel|reels|tv)/([A-Za-z0-9_-]{5,})`)
	instaCtx    = regexp.MustCompile(`"contextJSON":"((?:[^"\\]|\\.)*)"`)
	instaImg    = regexp.MustCompile(`class="EmbeddedMediaImage"[^>]*?src="([^"]+)"`)
)

// igMedia - одна часть поста.
type igMedia struct {
	Video  bool
	URL    string // фото: display_url, видео: video_url
	Width  int
	Height int
}

type igNode struct {
	IsVideo    bool   `json:"is_video"`
	DisplayURL string `json:"display_url"`
	VideoURL   string `json:"video_url"`
	Dimensions struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"dimensions"`
	Owner struct {
		Username string `json:"username"`
	} `json:"owner"`
	Sidecar struct {
		Edges []struct {
			Node igNode `json:"node"`
		} `json:"edges"`
	} `json:"edge_sidecar_to_children"`
}

// instaShortcode достаёт код поста из ссылки instagram.com/p/…, /reel/…, /tv/….
func instaShortcode(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	if h != "instagram.com" && !strings.HasSuffix(h, ".instagram.com") {
		return ""
	}
	if m := instaCode.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	return ""
}

func (n igNode) media() igMedia {
	m := igMedia{Video: n.IsVideo, URL: n.DisplayURL, Width: n.Dimensions.Width, Height: n.Dimensions.Height}
	if n.IsVideo {
		m.URL = n.VideoURL
	}
	return m
}

// parseInstaEmbed разбирает страницу для вставки: части поста и автора.
func parseInstaEmbed(page string) ([]igMedia, string) {
	if m := instaCtx.FindStringSubmatch(page); m != nil {
		var inner string
		var ctx struct {
			GQL struct {
				Media *igNode `json:"shortcode_media"`
			} `json:"gql_data"`
		}
		if json.Unmarshal([]byte(`"`+m[1]+`"`), &inner) == nil && json.Unmarshal([]byte(inner), &ctx) == nil && ctx.GQL.Media != nil {
			root := ctx.GQL.Media
			var out []igMedia
			for _, e := range root.Sidecar.Edges {
				if md := e.Node.media(); md.URL != "" {
					out = append(out, md)
				}
			}
			if len(out) == 0 {
				if md := root.media(); md.URL != "" {
					out = append(out, md)
				}
			}
			if len(out) > 0 {
				return out, root.Owner.Username
			}
		}
	}
	// запасной путь: данных нет, но картинка на странице есть (одно фото)
	if m := instaImg.FindStringSubmatch(page); m != nil {
		return []igMedia{{URL: strings.ReplaceAll(m[1], "&amp;", "&")}}, ""
	}
	return nil, ""
}

func instaGet(ctx context.Context, raw string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", instaUA)
	resp, err := instaClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("instagram: HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// instaPost читает пост. Ошибка значит только «не вышло», дальше пробуем yt-dlp.
func instaPost(ctx context.Context, code string) ([]igMedia, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := instaGet(ctx, "https://www.instagram.com/p/"+code+"/embed/captioned/")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, "", err
	}
	media, owner := parseInstaEmbed(string(body))
	if len(media) == 0 {
		return nil, "", fmt.Errorf("instagram: no media on the embed page")
	}
	return media, owner, nil
}

func hasPhoto(ms []igMedia) bool {
	for _, m := range ms {
		if !m.Video {
			return true
		}
	}
	return false
}

func instaProbe(link string, media []igMedia, owner string, max int) *Probe {
	if len(media) > max {
		media = media[:max]
	}
	title := "Instagram"
	if owner != "" {
		title += " · @" + owner
	}
	label := T("🖼 Картинка", "🖼 Picture")
	switch {
	case len(media) > 1:
		label = fmt.Sprintf(T("📥 Всё (%d)", "📥 All (%d)"), len(media))
	case media[0].Video:
		label = T("🎬 Видео", "🎬 Video")
	}
	return &Probe{URL: link, Title: title, Insta: media, Choices: []Choice{{Label: label, Mode: "insta"}}}
}

// instaDownload качает части поста по прямым ссылкам (только с серверов Инсты).
func instaDownload(ctx context.Context, pr *Probe, dir string, progress func(string)) ([]Item, error) {
	var items []Item
	for i, m := range pr.Insta {
		u, err := url.Parse(m.URL)
		if err != nil || u.Scheme != "https" || !instaCDN(u.Hostname()) {
			continue
		}
		ext, kind := "jpg", "photo"
		if m.Video {
			ext, kind = "mp4", "video"
		}
		if len(pr.Insta) > 1 {
			progress(fmt.Sprintf("%d/%d", i+1, len(pr.Insta)))
		}
		path := filepath.Join(dir, fmt.Sprintf("instagram_%02d.%s", i+1, ext))
		if err := saveURL(ctx, m.URL, path); err != nil {
			return nil, &Failed{T("Инста не отдала файл, попробуй ещё раз.", "Instagram did not give the file, try again.")}
		}
		items = append(items, Item{Path: path, Kind: kind, Title: pr.Title, Width: m.Width, Height: m.Height})
	}
	if len(items) == 0 {
		return nil, &Failed{T("Скачалось пусто: возможно, сайт отдал только превью.", "Nothing was downloaded: the site may have given only a preview.")}
	}
	return items, nil
}

func instaCDN(h string) bool {
	h = strings.ToLower(h)
	return strings.HasSuffix(h, ".cdninstagram.com") || strings.HasSuffix(h, ".fbcdn.net")
}

func saveURL(ctx context.Context, raw, path string) error {
	resp, err := instaGet(ctx, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 2<<30)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
