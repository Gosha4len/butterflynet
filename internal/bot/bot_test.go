package bot

import (
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVideoChoices(t *testing.T) {
	formats := []ytFormat{
		{FormatID: "a", VCodec: "none", ACodec: "mp4a"}, // только звук
		{FormatID: "v1080vp9", Width: 1920, Height: 1080, VCodec: "vp9", ACodec: "none", TBR: 3000},
		{FormatID: "v1080avc", Width: 1920, Height: 1080, VCodec: "avc1.640028", ACodec: "none", TBR: 2500},
		{FormatID: "v720", Width: 1280, Height: 720, VCodec: "avc1", ACodec: "none"},
		{FormatID: "v480", Width: 854, Height: 480, VCodec: "avc1", ACodec: "none"},
		{FormatID: "v360", Width: 640, Height: 360, VCodec: "avc1", ACodec: "mp4a"}, // со звуком
		{FormatID: "v240", Width: 426, Height: 240, VCodec: "avc1", ACodec: "none"},
		{FormatID: "v2160", Width: 3840, Height: 2160, VCodec: "vp9", ACodec: "none"}, // выше потолка
	}
	ch := videoChoices(formats, 1080, 0)
	ch = fitChoices(context.Background(), ch, 50<<20)
	if len(ch) != maxButtons {
		t.Fatalf("кнопок %d, ждали %d: %+v", len(ch), maxButtons, ch)
	}
	want := []string{"🎬 1080p", "🎬 720p", "🎬 480p", "🎬 360p"}
	for i, w := range want {
		if ch[i].Label != w {
			t.Errorf("кнопка %d: %q, ждали %q", i, ch[i].Label, w)
		}
	}
	if !strings.HasPrefix(ch[0].Fmt, "v1080avc+bestaudio") {
		t.Errorf("1080: ждали H.264, а %q", ch[0].Fmt)
	}
	if ch[3].Fmt != "v360/v360+bestaudio" {
		t.Errorf("360 со звуком: %q", ch[3].Fmt)
	}
}

func TestVerticalReel(t *testing.T) {
	// рилс 1080×1920 - это «1080p», а не 1920
	ch := videoChoices([]ytFormat{{FormatID: "r", Width: 1080, Height: 1920, VCodec: "avc1", ACodec: "aac"}}, 1080, 0)
	if len(ch) != 1 || ch[0].Label != "🎬 1080p" {
		t.Fatalf("%+v", ch)
	}
}

func TestOnlyAboveCap(t *testing.T) {
	ch := videoChoices([]ytFormat{
		{FormatID: "big", Width: 3840, Height: 2160, VCodec: "vp9"},
		{FormatID: "mid", Width: 2560, Height: 1440, VCodec: "vp9"},
	}, 1080, 0)
	if len(ch) != 1 || !strings.HasPrefix(ch[0].Fmt, "mid") {
		t.Fatalf("ждали самый маленький из доступных: %+v", ch)
	}
}

func TestMakeProbe(t *testing.T) {
	audio := &ytInfo{Title: "трек", Formats: []ytFormat{{FormatID: "a", VCodec: "none", ACodec: "opus"}}}
	if p := makeProbe(context.Background(), "u", audio, 1080, 50<<20); len(p.Choices) != 2 || p.Choices[0].Mode != "mp3" || p.Choices[1].Mode != "orig" {
		t.Errorf("звук: %+v", p.Choices)
	}
	img := &ytInfo{Title: "пин", Ext: "jpg"}
	if p := makeProbe(context.Background(), "u", img, 1080, 50<<20); len(p.Choices) != 1 || p.Choices[0].Mode != "best" {
		t.Errorf("картинка: %+v", p.Choices)
	}
	car := &ytInfo{Type: "playlist", Entries: []*ytInfo{{ID: "1"}, nil, {ID: "2"}, {ID: "3"}}}
	if p := makeProbe(context.Background(), "u", car, 1080, 50<<20); len(p.Choices) != 1 || p.Choices[0].Label != "📥 Всё (3)" {
		t.Errorf("карусель: %+v", p.Choices)
	}
	one := &ytInfo{Type: "playlist", Entries: []*ytInfo{{Formats: []ytFormat{{FormatID: "v", Width: 720, Height: 1280, VCodec: "avc1"}}}}}
	if p := makeProbe(context.Background(), "u", one, 1080, 50<<20); p.Choices[0].Label != "🎬 720p" || p.Choices[len(p.Choices)-1].Mode != "mp3" {
		t.Errorf("карусель из одного видео: %+v", p.Choices)
	}
}

func TestSpotify(t *testing.T) {
	for u, want := range map[string]bool{
		"https://open.spotify.com/track/xyz":  true,
		"https://spotify.link/abc":            true,
		"https://www.instagram.com/reel/abc/": false,
		"https://notspotify.link.evil.com/x":  false,
		"https://evil.com/open.spotify.com/x": false,
	} {
		if isSpotify(u) != want {
			t.Errorf("%s: ждали %v", u, want)
		}
	}
}

func TestReason(t *testing.T) {
	cases := map[string]string{
		"ERROR: [instagram] abc: Requested content is not available, rate-limit reached or login required": "Сайт просит войти",
		"ERROR: Unsupported URL: https://example.com":                                                      "не поддерживается",
		"ERROR: [youtube] x: Private video":                                                                "закрытый",
		"WARNING: a\nERROR: что-то странное":                                                               "что-то странное",
		"": "неизвестная ошибка",
	}
	for in, want := range cases {
		if got := reason(context.Background(), in); !strings.Contains(got, want) {
			t.Errorf("%q → %q, ждали «%s»", in, got, want)
		}
	}
}

func TestProgressText(t *testing.T) {
	if got := progressText(context.Background(), "5000000|10000000|NA|2500000"); got != "50% из 10 МБ · 2.5 МБ/с" {
		t.Errorf("%q", got)
	}
	if got := progressText(context.Background(), "100|NA|200|NA"); got != "50% из 0 МБ" {
		t.Errorf("оценка размера: %q", got)
	}
	if got := progressText(context.Background(), "200|200|NA|NA"); got != "собираю файл…" {
		t.Errorf("конец: %q", got)
	}
	if progressText(context.Background(), "мусор") != "" {
		t.Error("мусор должен давать пусто")
	}
}

func TestURLRegex(t *testing.T) {
	got := urlRe.FindString("смотри https://www.instagram.com/reel/AbC_1-2/?igsh=xyz ахах")
	if got != "https://www.instagram.com/reel/AbC_1-2/?igsh=xyz" {
		t.Errorf("%q", got)
	}
}

// Длина тела multipart, посчитанная заранее, должна совпасть с реальной, а сервер - разобрать поля и файл.
func TestMultipartUpload(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, `трек "1".mp3`)
	content := strings.Repeat("x", 100000)
	os.WriteFile(fp, []byte(content), 0o600)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/botTOKEN/sendAudio") {
			t.Errorf("путь %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if int64(len(body)) != r.ContentLength {
			t.Errorf("длина: заявлено %d, пришло %d", r.ContentLength, len(body))
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("multipart: %v", err)
		}
		if r.FormValue("chat_id") != "42" || r.FormValue("title") != "Трек" {
			t.Errorf("поля: %v", r.MultipartForm.Value)
		}
		f, h, err := r.FormFile("audio")
		if err != nil {
			t.Fatalf("файл: %v", err)
		}
		data, _ := io.ReadAll(f)
		if string(data) != content {
			t.Error("содержимое файла не совпало")
		}
		if h.Filename != `трек "1".mp3` {
			t.Errorf("имя файла %q", h.Filename)
		}
		_ = multipart.ErrMessageTooLarge
		w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer srv.Close()

	tg := NewTG(srv.URL, "TOKEN")
	err := tg.Upload(context.Background(), "sendAudio", map[string]string{"chat_id": "42", "title": "Трек"},
		[]FilePart{{"audio", fp}}, nil)
	if err != nil {
		t.Fatal(err)
	}
}

// Ошибки сети не должны содержать адрес с токеном.
func TestTokenNotInErrors(t *testing.T) {
	tg := NewTG("http://127.0.0.1:1", "123456:SECRET")
	err := tg.Call(context.Background(), "getMe", map[string]any{}, nil)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("ошибка выдаёт токен или её нет: %v", err)
	}
}

func TestAPIErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`))
	}))
	defer srv.Close()
	tg := NewTG(srv.URL, "T")
	if err := tg.Edit(context.Background(), 1, 2, "x", nil); err != nil {
		t.Errorf("not modified должен глушиться: %v", err)
	}
}

func TestCollect(t *testing.T) {
	dir := t.TempDir()
	write := func(n, s string) { os.WriteFile(filepath.Join(dir, n), []byte(s), 0o600) }
	write("Клип [abc].mp4", "v")
	write("Клип [abc].jpg", "обложка") // обложка видео - не отдельная картинка
	write("Пин [p1].jpg", "картинка")
	write(infoFile, `{"id":"abc","title":"Клип","uploader":"Автор","duration":12.7,"width":1080,"height":1920}`+"\n")
	items, err := collect(context.Background(), dir, "/nonexistent/ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("ждали 2 файла: %+v", items)
	}
	v := items[0]
	if v.Kind != "video" || v.Title != "Клип" || v.Performer != "Автор" || v.Duration != 12 || v.Width != 1080 {
		t.Errorf("видео: %+v", v)
	}
	if items[1].Kind != "photo" {
		t.Errorf("картинка: %+v", items[1])
	}
}

func TestKeyboard(t *testing.T) {
	kb := keyboard(context.Background(), "ab12", &Probe{Choices: []Choice{{Label: "1"}, {Label: "2"}, {Label: "3"}}})
	if len(kb.Rows) != 3 || len(kb.Rows[0]) != 2 || len(kb.Rows[1]) != 1 || kb.Rows[2][0].Data != "x:ab12" {
		t.Errorf("%+v", kb.Rows)
	}
	if kb.Rows[1][0].Data != "dl:ab12:2" || len(kb.Rows[0][0].Data) > 64 {
		t.Errorf("callback_data: %+v", kb.Rows)
	}
}

func TestAttempts(t *testing.T) {
	b := &Bot{cfg: &Config{Aria2: true}}
	for u, want := range map[string]string{
		"https://www.youtube.com/watch?v=x":     "[{true false} {false false}]",
		"https://youtu.be/x":                    "[{true false} {false false}]",
		"https://music.youtube.com/watch?v=x":   "[{true false} {false false}]",
		"https://www.instagram.com/reel/abc/":   "[{false true} {false false}]",
		"https://notyoutube.com.evil.org/watch": "[{false true} {false false}]",
	} {
		if got := fmt.Sprint(b.attempts(u)); got != want {
			t.Errorf("%s: %s, ждали %s", u, got, want)
		}
	}
	b.cfg.Aria2 = false
	if got := fmt.Sprint(b.attempts("https://soundcloud.com/a/b")); got != "[{false false}]" {
		t.Errorf("без aria2: %s", got)
	}
}

func TestProgressNeverGoesBack(t *testing.T) {
	pt := &progTrack{}
	pt.text(context.Background(), "930|1000|NA|NA")
	if got := pt.text(context.Background(), "930|NA|1050|NA"); !strings.HasPrefix(got, "93%") { // оценка размера выросла
		t.Fatalf("went back: %q", got)
	}
	if got := pt.text(context.Background(), "50|500|NA|NA"); !strings.HasPrefix(got, "часть 2 · 10%") { // начался звук
		t.Fatalf("second file: %q", got)
	}
}

func TestStopJob(t *testing.T) {
	b := &Bot{jobs: map[string]context.CancelFunc{}}
	ctx, stop := context.WithCancel(context.Background())
	b.jobs[jobKey(1, 2)] = stop
	if !b.stopJob(1, 2) || ctx.Err() == nil {
		t.Fatal("must stop")
	}
	if b.stopJob(1, 3) {
		t.Fatal("no such job")
	}
}

func TestSearchKeyboard(t *testing.T) {
	pr := &Probe{OneCol: true, Choices: []Choice{{Label: "▶️ a"}, {Label: "▶️ b"}, {Label: "▶️ c"}}}
	kb := keyboard(context.Background(), "id", pr)
	if len(kb.Rows) != 4 || len(kb.Rows[0]) != 1 || len(kb.Rows[2]) != 1 { // 3 варианта + «Отмена»
		t.Fatalf("%+v", kb.Rows)
	}
	pr = &Probe{Cols: 1, Choices: []Choice{{Label: "🎵 song"}, {Label: "▶️ a"}, {Label: "▶️ b"}}}
	if kb := keyboard(context.Background(), "id", pr); len(kb.Rows) != 4 {
		t.Fatalf("%+v", kb.Rows)
	}
	if clock(194.07) != " · 3:14" || clock(0) != "" || clock(3725) != " · 1:02:05" {
		t.Fatal(clock(194.07))
	}
}

func TestSearchPaging(t *testing.T) {
	first := &Probe{Query: "мем", Choices: []Choice{{Label: "▶️ a"}}}
	first.Search = &pages{list: []*Probe{first}}
	rows := func(pr *Probe) []string {
		var out []string
		for _, r := range keyboard(context.Background(), "id", pr).Rows {
			for _, b := range r {
				out = append(out, b.Text+"|"+b.Data+"|"+b.URL)
			}
		}
		return out
	}
	got := strings.Join(rows(first), "\n")
	if strings.Contains(got, "pg:id:-") || !strings.Contains(got, "pg:id:1") ||
		!strings.Contains(got, "tiktok.com/search?q=%D0%BC%D0%B5%D0%BC") {
		t.Fatalf("first page:\n%s", got)
	}
	second := &Probe{Query: "мем", Page: 1, Search: first.Search, Choices: []Choice{{Label: "▶️ b"}}}
	first.Search.put(1, second)
	got = strings.Join(rows(second), "\n")
	if !strings.Contains(got, "pg:id:0") || !strings.Contains(got, "pg:id:2") {
		t.Fatalf("second page:\n%s", got)
	}
	first.Search.setEnd(2) // третья страница пустая: вперёд уже нельзя, назад можно
	got = strings.Join(rows(second), "\n")
	if strings.Contains(got, "pg:id:2") || !strings.Contains(got, "pg:id:0") {
		t.Fatalf("after end:\n%s", got)
	}
	last := &Probe{Query: "мем", Page: maxPages - 1, Search: &pages{}}
	if strings.Contains(strings.Join(rows(last), "\n"), fmt.Sprintf("pg:id:%d", maxPages)) {
		t.Fatal("no page past maxPages")
	}
}
