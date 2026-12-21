package bot

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestConvertKB(t *testing.T) {
	if kb := convertKB(Item{Kind: "audio"}); kb == nil || kb.Rows[0][0].Data != "cv:v" {
		t.Fatal("audio must get the voice button")
	}
	if kb := convertKB(Item{Kind: "video", Duration: 30}); kb == nil || kb.Rows[0][0].Data != "cv:c" {
		t.Fatal("short video must get the circle button")
	}
	for _, it := range []Item{{Kind: "video", Duration: 61}, {Kind: "video"}, {Kind: "photo"}, {Kind: "file"}} {
		if convertKB(it) != nil {
			t.Fatalf("no button for %+v", it)
		}
	}
}

// Настоящий ffmpeg, если он есть: голосовое выходит Opus, кружок квадратный и не длиннее минуты.
func TestConvertFFmpeg(t *testing.T) {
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
