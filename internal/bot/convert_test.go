package bot

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func datas(kb *Keyboard) string {
	var out []string
	if kb != nil {
		for _, r := range kb.Rows {
			for _, x := range r {
				out = append(out, x.Data)
			}
		}
	}
	return strings.Join(out, " ")
}

func TestConvertKB(t *testing.T) {
	for _, c := range []struct {
		it   Item
		want string
	}{
		{Item{Kind: "audio", Path: "a.mp3"}, "cv:v cv:t cv:e"},
		{Item{Kind: "audio", Path: "a.m4a"}, "cv:v cv:t cv:e cv:m"},
		{Item{Kind: "video", Duration: 30}, "cv:m cv:t cv:c cv:g"},
		{Item{Kind: "video", Duration: 600}, "cv:m cv:t cv:c cv:g"},
		{Item{Kind: "photo"}, ""},
		{Item{Kind: "file"}, ""},
	} {
		if got := datas(convertKB(context.Background(), c.it)); got != c.want {
			t.Errorf("%+v: %q, want %q", c.it, got, c.want)
		}
	}
	kb := convertRows(context.Background(), "video", 30, false)
	if got := datas(dropButton(kb, "cv:m")); got != "cv:t cv:c cv:g" {
		t.Errorf("drop: %q", got)
	}
	if dropButton(convertRows(context.Background(), "voice", 3, false), "cv:m") != nil {
		t.Error("empty keyboard must be nil")
	}
}

func TestMediaOf(t *testing.T) {
	f := &TGFile{FileID: "x"}
	for want, m := range map[string]*Message{
		"video": {Video: f}, "audio": {Audio: f}, "voice": {Voice: f}, "note": {VideoNote: f},
		"": {Document: &TGFile{FileID: "x", FileName: "a.pdf", MimeType: "application/pdf"}},
	} {
		if _, got := mediaOf(m); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if _, k := mediaOf(&Message{Document: &TGFile{FileID: "x", FileName: "a.MKV"}}); k != "video" {
		t.Error("mkv by its name")
	}
	if g, _ := mediaOf(nil); g != nil {
		t.Error("nil message")
	}
}

func TestMP3Rate(t *testing.T) {
	const lim = 50 << 20
	if mp3Rate(200, lim) != 320 || mp3Rate(0, lim) != 192 {
		t.Fatal("short")
	}
	for _, d := range []int{1200, 3000, 6000} {
		if k := mp3Rate(d, lim); int64(d*k*1000/8) > lim {
			t.Errorf("%d s at %dk does not fit", d, k)
		}
	}
}

// Полный путь: человек прислал видео, нажал «Достать звук», получил MP3.
func TestConvertButtonFlow(t *testing.T) {
	t.Parallel()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	mk := func(name string, args ...string) []byte {
		p := filepath.Join(dir, name)
		if out, err := exec.Command(ff, append(append([]string{"-v", "error"}, args...), p)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		data, _ := os.ReadFile(p)
		return data
	}
	files := map[string][]byte{
		"loud":  mk("a.mp4", "-f", "lavfi", "-i", "testsrc=s=320x240:d=2", "-f", "lavfi", "-i", "sine=d=2", "-shortest"),
		"quiet": mk("b.mp4", "-f", "lavfi", "-i", "testsrc=s=320x240:d=2"),
	}
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := filepath.Base(r.URL.Path)
		if data, ok := files[method]; ok {
			w.Write(data)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, method+" "+string(body))
		mu.Unlock()
		if method == "getFile" {
			id := "loud"
			if strings.Contains(string(body), "quiet") {
				id = "quiet"
			}
			fmt.Fprintf(w, `{"ok":true,"result":{"file_path":%q}}`, id)
			return
		}
		io.WriteString(w, `{"ok":true,"result":{}}`)
	}))
	defer srv.Close()
	b := &Bot{cfg: &Config{FFmpeg: ff, Work: dir, Limit: 50 << 20}, tg: NewTG(srv.URL, "T"), sem: make(chan struct{}, 1)}
	press := func(id string) string {
		calls = nil
		b.convertButton(context.Background(), &CallbackQuery{ID: "1", Message: &Message{MessageID: 7,
			Markup:  convertRows(context.Background(), "video", 2, false),
			ReplyTo: &Message{Video: &TGFile{FileID: id, FileName: "Мой ролик.mp4", Duration: 2}}}}, "m")
		return strings.Join(calls, "\n")
	}
	got := press("loud")
	if !strings.Contains(got, "sendAudio") || !strings.Contains(got, "Мой ролик.mp3") || !strings.Contains(got, "cv:v") {
		t.Fatalf("no mp3 sent: %.600q", got)
	}
	if got = press("quiet"); strings.Contains(got, "sendAudio") || !strings.Contains(got, "sendMessage") {
		t.Fatalf("silent video: %.600q", got)
	}
	if b.ffmpeg(context.Background(), trackArgs(filepath.Join(dir, "b.mp4"), "", filepath.Join(dir, "q.mp3"), 0, 0, 128, false, "t", "")) != errNoSound {
		t.Fatal("silent video must give errNoSound")
	}
	// плейлист под видом видео: ffmpeg не должен идти по его ссылкам
	seg := filepath.Join(dir, "seg.ts")
	mk("seg.ts", "-f", "lavfi", "-i", "sine=d=2", "-c:a", "aac")
	for name, text := range map[string]string{
		"hls":    "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n" + seg + "\n#EXT-X-ENDLIST\n",
		"concat": "ffconcat version 1.0\nfile '" + seg + "'\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		err := b.ffmpeg(context.Background(), trackArgs(p, "", p+".mp3", 0, 0, 128, false, "t", ""))
		if err == nil {
			t.Fatalf("%s playlist was opened", name)
		}
		t.Log(name, err)
	}
}

// Настоящий ffmpeg, если он есть: голосовое выходит Opus, кружок квадратный и не длиннее минуты.
func TestConvertFFmpeg(t *testing.T) {
	t.Parallel()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("no ffprobe")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command(ff, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	info := func(p, entries string) string {
		out, err := exec.Command(probe, "-v", "error", "-show_entries", entries, "-of", "csv=p=0", p).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	mp3 := filepath.Join(dir, "a.mp3")
	run("-v", "error", "-f", "lavfi", "-i", "sine=d=3", "-c:a", "libmp3lame", mp3)
	ogg := filepath.Join(dir, "v.ogg")
	run(voiceArgs(mp3, ogg)...)
	if got := info(ogg, "stream=codec_name,channels"); got != "opus,1" {
		t.Fatalf("voice: %q", got)
	}
	mp4 := filepath.Join(dir, "in.mp4")
	run("-v", "error", "-f", "lavfi", "-i", "testsrc=s=1280x720:d=70", "-f", "lavfi", "-i", "sine=d=70",
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", mp4)
	note := filepath.Join(dir, "c.mp4")
	run(circleArgs(mp4, note)...)
	if got := info(note, "stream=width,height"); !strings.HasPrefix(got, "480,480") {
		t.Fatalf("circle size: %q", got)
	}
	if d, _ := strconv.ParseFloat(info(note, "format=duration"), 64); d < 59 || d > 60.5 {
		t.Fatalf("circle length: %v", d)
	}
}
