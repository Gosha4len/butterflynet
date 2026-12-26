package bot

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// Файл больше 20 МБ: бот отправил, сохранил копию, и кнопка под ним работает без getFile.
func TestKeepBigFile(t *testing.T) {
	t.Parallel()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	work := filepath.Join(dir, "jobs")
	os.MkdirAll(work, 0o700)
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, filepath.Base(r.URL.Path)+" "+string(body[:min(len(body), 1500)]))
		io.WriteString(w, `{"ok":true,"result":{"message_id":55}}`)
	}))
	defer srv.Close()
	b := &Bot{cfg: &Config{FFmpeg: ff, Work: work, Limit: 50 << 20}, tg: NewTG(srv.URL, "T"), sem: make(chan struct{}, 1),
		wait: map[int64]string{}, settings: &config.Settings{Owner: 1, KeepHours: 1}}
	ctx := context.Background()
	send := func() {
		p := filepath.Join(work, "big.mp4")
		if out, err := exec.Command(ff, "-y", "-v", "error", "-f", "lavfi", "-i", "testsrc=s=160x120:d=3", "-f", "lavfi", "-i", "sine=d=3", p).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		pad := make([]byte, 21<<20) // пустой блок free: файл большой, а видео короткое
		binary.BigEndian.PutUint32(pad, uint32(len(pad)))
		copy(pad[4:], "free")
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		f.Write(pad)
		f.Close()
		calls = nil
		if err := b.sendOne(ctx, 9, Item{Path: p, Kind: "video", Duration: 3}); err != nil {
			t.Fatal(err)
		}
	}
	msg := &Message{MessageID: 55, Chat: Chat{ID: 9}, Video: &TGFile{FileID: "x", FileSize: 21 << 20, Duration: 3}}
	press := func() string {
		calls = nil
		b.convertButton(ctx, &CallbackQuery{ID: "1", Message: msg}, "m")
		return strings.Join(calls, "\n")
	}

	send()
	if !strings.Contains(calls[0], "cv:m") || b.kept(9, 55) == "" {
		t.Fatal("no buttons or no copy")
	}
	if got := press(); !strings.Contains(got, "sendAudio") || strings.Contains(got, "getFile") {
		t.Fatalf("%.500q", got)
	}
	if b.kept(8, 55) != "" {
		t.Fatal("a copy of another chat")
	}
	old := time.Now().Add(-61 * time.Minute)
	os.Chtimes(b.keepPath(9, 55), old, old)
	if got := press(); strings.Contains(got, "sendAudio") {
		t.Fatal("the time is over")
	}
	b.sweep()
	if fileExists(b.keepPath(9, 55)) {
		t.Fatal("old copy stays on the disk")
	}

	b.settings.KeepHours = 0 // «не хранить»
	send()
	if strings.Contains(calls[0], "cv:m") || fileExists(b.keepPath(9, 55)) {
		t.Fatal("must not keep")
	}
}
