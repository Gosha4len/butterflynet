package bot

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Gosha4len/butterflynet/internal/config"
)

func TestSizesOnButtons(t *testing.T) {
	t.Parallel()
	ctx := withLang(context.Background(), "ru")
	info := &ytInfo{Title: "с наступившим", Duration: 1500, Formats: []ytFormat{
		{FormatID: "140", Ext: "m4a", VCodec: "none", ACodec: "mp4a", Size: 24e6},
		{FormatID: "251", Ext: "webm", VCodec: "none", ACodec: "opus", Size: 90e6},
		{FormatID: "137", Width: 1920, Height: 1080, VCodec: "avc1", ACodec: "none", Size: 362e6},
		{FormatID: "136", Width: 1280, Height: 720, VCodec: "avc1", ACodec: "none", SizeAbt: 170e6},
		{FormatID: "135", Width: 854, Height: 480, VCodec: "avc1", ACodec: "none", TBR: 400}, // 75 МБ
		{FormatID: "134", Width: 640, Height: 360, VCodec: "avc1", ACodec: "none", Size: 40e6},
		{FormatID: "133", Width: 426, Height: 240, VCodec: "avc1", ACodec: "none", Size: 20e6},
	}}
	pr := makeProbe(ctx, "u", info, 1080, 50<<20)
	var got []string
	for _, c := range pr.Choices {
		got = append(got, c.Label)
	}
	want := "🎬 1080p · 386 МБ ✂️|🎬 720p · 194 МБ ✂️|🎬 480p · 99 МБ ✂️|🎬 240p · 44 МБ|🎵 MP3 320 ✂️"
	if strings.Join(got, "|") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
	if !strings.Contains(pr.Ask, "50 МБ") {
		t.Errorf("scissors are not explained: %q", pr.Ask)
	}
	// свой сервер Telegram: всё одним файлом
	pr = makeProbe(ctx, "u", info, 1080, 2000<<20)
	if pr.Ask != "" || strings.Contains(pr.Choices[0].Label, "✂️") || pr.Choices[3].Label != "🎬 360p · 64 МБ" {
		t.Errorf("big limit: %q %+v", pr.Ask, pr.Choices)
	}
	// стрим на 12 часов: то, что не отправить и частями, не предлагаем
	info.Formats[2].Size, info.Formats[3].SizeAbt = 9e9, 4e9
	if pr = makeProbe(ctx, "u", info, 1080, 50<<20); !strings.HasPrefix(pr.Choices[0].Label, "🎬 480p") {
		t.Errorf("too big is offered: %+v", pr.Choices)
	}
}

// Настоящий ffmpeg: каждая часть влезает, открывается, а вместе они дают всё видео.
// BFNET_BIG=1 - то же с файлом на сотни мегабайт и настоящим лимитом 50 МБ.
func TestBigFileInParts(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("no ffprobe")
	}
	secs, rate, frame, limit := 40, "1M", "320x180", int64(1<<20)
	if os.Getenv("BFNET_BIG") != "" {
		secs, rate, frame, limit = 64, "50M", "1280x720", 50<<20
	}
	length := func(p string) float64 {
		out, err := exec.Command(probe, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", p).Output()
		if err != nil {
			t.Fatalf("%s does not open: %v", p, err)
		}
		f, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		return f
	}
	got := t.TempDir()
	var captions []string
	total, n := 0.0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ty, p, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); strings.HasPrefix(ty, "multipart/") {
			mr := multipart.NewReader(r.Body, p["boundary"])
			for {
				part, err := mr.NextPart()
				if err != nil {
					break
				}
				if part.FormName() == "caption" {
					c, _ := io.ReadAll(part)
					captions = append(captions, string(c))
				}
				if part.FileName() == "" || part.FormName() == "thumbnail" {
					continue
				}
				n++
				out := filepath.Join(got, strconv.Itoa(n)+filepath.Ext(part.FileName()))
				f, _ := os.Create(out)
				size, _ := io.Copy(f, part)
				f.Close()
				if size > limit {
					t.Errorf("part %d is %d bytes", n, size)
				}
				total += length(out)
			}
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":5}}`)
	}))
	defer srv.Close()
	b := &Bot{cfg: &Config{Work: t.TempDir(), FFmpeg: ff, Limit: limit}, tg: NewTG(srv.URL, "T"),
		settings: &config.Settings{Owner: 1, Lang: "ru"}}
	ctx := withLang(context.Background(), "ru")
	for _, c := range []struct {
		name, kind string
		duration   int
		args       []string
	}{
		{"100% видео [x].mp4", "video", secs, []string{"-c:v", "libx264", "-preset", "ultrafast", "-b:v", rate, "-g", "30", "-c:a", "aac", "-shortest"}},
		{"без длины [x].mp4", "file", 0, []string{"-c:v", "libx264", "-preset", "ultrafast", "-b:v", rate, "-g", "30", "-c:a", "aac", "-shortest"}},
		{"звук.mp3", "audio", 0, []string{"-map", "1:a", "-t", strconv.Itoa(secs), "-b:a", "320k"}},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, c.name)
		args := append([]string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=" + frame + ":r=30:d=" + strconv.Itoa(secs) + ",noise=alls=60:allf=t",
			"-f", "lavfi", "-i", "sine=d=" + strconv.Itoa(secs)}, c.args...)
		if out, err := exec.Command(ff, append(args, p)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		size := fileSize(p)
		if size <= limit {
			if c.kind == "audio" {
				continue // в большом прогоне звук и так влезает
			}
			t.Fatalf("%s is only %d bytes", c.name, size)
		}
		captions, total, n = nil, 0, 0
		rest, skipped, err := b.sendBig(ctx, 1, 2, []Item{{Path: p, Kind: c.kind, Title: "Ролик", Duration: c.duration}, {Path: "small.jpg", Kind: "photo"}}, nil)
		if err != nil || len(skipped) > 0 || len(rest) != 1 {
			t.Fatalf("%s: %v %v %v", c.name, err, skipped, rest)
		}
		if want := length(p); total < want-1 || total > want+1 || n < 2 {
			t.Errorf("%s: %d parts give %.1f s of %.1f", c.name, n, total, want)
		}
		if most := int(size/limit) * 3 / 2; n > most+1 {
			t.Errorf("%s: %d parts is too many for %d bytes", c.name, n, size)
		}
		if last := captions[len(captions)-1]; !strings.Contains(last, "Часть "+strconv.Itoa(n)+" из "+strconv.Itoa(n)) {
			t.Errorf("caption: %q", last)
		}
		t.Logf("%s: %d МБ -> %d частей", c.name, size/1e6, n)
	}
}
