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

	"github.com/Gosha4len/butterflynet/internal/config"
)

func TestParseRange(t *testing.T) {
	for in, want := range map[string]string{
		"0:45 1:15": "45 75", "с 0:45 до 1:15": "45 75", "45-75": "45 75", "0.45 – 1.15": "45 75",
		"from 5 to 12 sec": "5 12", "5 сек, 12 сек": "5 12", "1:02:03": "3723 0", "0 10": "0 10", "0:45\n1:15": "45 75",
	} {
		f, to, ok := parseRange(in)
		if got := fmt.Sprint(f, " ", to); !ok || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "привет", "Blink 182", "0:45 1:15 2:00", "10 0", "24K Magic"} {
		if _, _, ok := parseRange(bad); ok {
			t.Errorf("%q must not be a time", bad)
		}
	}
}

func TestSplitName(t *testing.T) {
	for in, want := range map[string][2]string{
		"Скриптонит - Положение": {"Скриптонит", "Положение"}, "Положение": {"", "Положение"},
		"A \u2014 B - C": {"A \u2014 B", "C"}, "Jay-Z": {"", "Jay-Z"},
	} {
		if a, b := splitName(in); a != want[0] || b != want[1] {
			t.Errorf("%q: %q %q", in, a, b)
		}
	}
}

func TestLangFor(t *testing.T) {
	b := &Bot{settings: &config.Settings{Owner: 1, Lang: "ru", Langs: map[int64]string{5: "ru"}}}
	for _, c := range []struct {
		u    User
		want string
	}{
		{User{ID: 1, LanguageCode: "en"}, "ru"}, {User{ID: 2, LanguageCode: "en-US"}, "en"}, {User{ID: 3, LanguageCode: "ru"}, "ru"}, {User{ID: 4, LanguageCode: ""}, "ru"},
		{User{ID: 5, LanguageCode: "en"}, "ru"}, {User{ID: 6, LanguageCode: "ko"}, "en"}, {User{ID: 7, LanguageCode: "kk"}, "ru"},
	} {
		if got := b.langFor(&c.u); got != c.want {
			t.Errorf("%+v: %s, want %s", c.u, got, c.want)
		}
	}
	en, ru := withLang(context.Background(), "en"), withLang(context.Background(), "ru")
	if T(en, "да", "yes") != "yes" || T(ru, "да", "yes") != "да" || strings.Contains(helpText(en), "Кидай") {
		t.Error("two people at once must each get their own language")
	}
}

// Весь путь через поддельный Telegram: кнопка, вопрос, ответ человека, готовый файл.
func TestEditFlow(t *testing.T) {
	t.Parallel()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	fp, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("no ffprobe")
	}
	dir := t.TempDir()
	files := map[string][]byte{}
	mk := func(name string, args ...string) {
		p := filepath.Join(dir, name)
		if out, err := exec.Command(ff, append(append([]string{"-v", "error"}, args...), p)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		files[name], _ = os.ReadFile(p)
	}
	mk("cover.jpg", "-f", "lavfi", "-i", "color=red:s=601x401", "-frames:v", "1")
	mk("song.mp3", "-f", "lavfi", "-i", "sine=d=20", "-i", filepath.Join(dir, "cover.jpg"), "-map", "0", "-map", "1", "-c:v", "copy", "-disposition:v", "attached_pic")
	mk("clip.mp4", "-f", "lavfi", "-i", "testsrc=s=321x241:d=20:r=50", "-f", "lavfi", "-i", "sine=d=20", "-pix_fmt", "yuv444p", "-shortest")
	mk("quiet.mp4", "-f", "lavfi", "-i", "testsrc=s=320x240:d=8")

	var mu sync.Mutex
	var calls []string
	sent := map[string]string{} // метод - путь к пришедшему файлу
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := filepath.Base(r.URL.Path)
		if data, ok := files[method]; ok {
			w.Write(data)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			r.ParseMultipartForm(50 << 20)
			line := method + fmt.Sprint(r.MultipartForm.Value)
			for field, h := range r.MultipartForm.File {
				line += " " + field + "=" + h[0].Filename
				if field == "thumbnail" {
					continue
				}
				f, _ := h[0].Open()
				data, _ := io.ReadAll(f)
				sent[method] = filepath.Join(dir, "got-"+method)
				os.WriteFile(sent[method], data, 0o600)
			}
			calls = append(calls, line)
		} else {
			body, _ := io.ReadAll(r.Body)
			calls = append(calls, method+" "+string(body))
			if method == "getFile" {
				for n := range files {
					if strings.Contains(string(body), n) {
						fmt.Fprintf(w, `{"ok":true,"result":{"file_path":%q}}`, n)
						return
					}
				}
			}
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":99}}`)
	}))
	defer srv.Close()
	b := &Bot{cfg: &Config{FFmpeg: ff, Work: dir, Limit: 50 << 20}, tg: NewTG(srv.URL, "T"), sem: make(chan struct{}, 1),
		wait: map[int64]string{}, settings: &config.Settings{Owner: 1, Lang: "ru"}}
	ctx := context.Background()
	probe := func(method, entries string) string {
		out, err := exec.Command(fp, "-v", "error", "-show_entries", entries, "-of", "csv=p=0", sent[method]).Output()
		if err != nil {
			t.Fatalf("%s: %v\n%s", method, err, strings.Join(calls, "\n"))
		}
		return strings.TrimSpace(string(out))
	}
	length := func(method string, want float64) {
		t.Helper()
		if d, _ := strconv.ParseFloat(probe(method, "format=duration"), 64); d < want-0.3 || d > want+0.3 {
			t.Errorf("%s: %v s, want %v", method, d, want)
		}
	}
	do := func(m *Message, kind string, answer *Message) bool {
		calls, sent = nil, map[string]string{}
		m.MessageID = 7
		b.convertButton(ctx, &CallbackQuery{ID: "1", Message: m}, kind)
		answer.Chat.ID = m.Chat.ID
		return b.editInput(ctx, answer)
	}
	clip := &Message{Video: &TGFile{FileID: "clip.mp4", Duration: 20, FileName: "clip.mp4"}}
	song := &Message{Audio: &TGFile{FileID: "song.mp3", Duration: 20, FileName: "song.mp3", Title: "Old", Performer: "Band"}}

	if !do(clip, "t", &Message{Text: "0:05 0:09"}) {
		t.Fatal("answer ignored")
	}
	length("sendVideo", 4)
	if !do(clip, "g", &Message{Text: "2-6"}) {
		t.Fatal("answer ignored")
	}
	length("sendAnimation", 4)
	if got := probe("sendAnimation", "stream=codec_type,width,height,r_frame_rate"); !strings.HasPrefix(got, "video,320,240,30/1") || strings.Contains(got, "audio") {
		t.Errorf("gif: %q", got)
	}
	do(&Message{Video: &TGFile{FileID: "quiet.mp4", Duration: 8}}, "t", &Message{Text: "3"})
	length("sendVideo", 5)

	do(song, "t", &Message{Text: "с 3 до 10"})
	length("sendAudio", 7)
	if got := probe("sendAudio", "stream=codec_name:format_tags=title,artist"); !strings.Contains(got, "mjpeg") || !strings.Contains(got, "Old") || !strings.Contains(got, "Band") {
		t.Errorf("cut song lost its tags or cover: %q", got)
	}
	do(song, "e", &Message{Text: "Скриптонит - Положение"})
	length("sendAudio", 20)
	if got := probe("sendAudio", "stream=codec_name,width:format_tags=title,artist"); !strings.Contains(got, "Положение") || !strings.Contains(got, "Скриптонит") || !strings.Contains(got, "mjpeg") {
		t.Errorf("rename: %q", got)
	}
	do(&Message{Audio: &TGFile{FileID: "song.mp3", Duration: 20, FileName: "song.mp3", Title: "Old"}}, "e", &Message{Photo: []PhotoSize{{FileID: "cover.jpg"}}})
	if got := strings.Join(calls, "\n"); !strings.Contains(got, "sendAudio") || !strings.Contains(got, "thumbnail=") || !strings.Contains(got, "title:[Old]") {
		t.Errorf("cover: %s", got)
	}

	// плохое время: переспросить и ждать дальше
	if !do(clip, "t", &Message{Text: "0:30 0:40"}) || sent["sendVideo"] != "" {
		t.Error("a part after the end must be refused")
	}
	if !b.editInput(ctx, &Message{Text: "1 3"}) || sent["sendVideo"] == "" {
		t.Error("the second try must work")
	}
	// человек передумал: сообщение идёт обычной дорогой
	if do(clip, "t", &Message{Text: "https://youtu.be/x"}) || do(clip, "t", &Message{Text: "Imagine Dragons"}) || do(clip, "t", song) {
		t.Error("another message must not be taken as an answer")
	}
	if b.editInput(ctx, &Message{Text: "1 3"}) {
		t.Error("no question, no answer")
	}
	if canConvert("video", "e") || canConvert("voice", "t") || canConvert("audio", "c") || canConvert("video", "x") {
		t.Error("forged button")
	}
}
