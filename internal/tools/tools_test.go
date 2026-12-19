package tools

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// Real lines from SHA2-256SUMS (yt-dlp), deno .sha256sum and FFmpeg-Builds checksums.sha256 (19.12.2026).
const sums = `64dc23fcd1838b1c085d20b4e60c63add7d8847f93348f58f28dc91ddf9a07cf  yt-dlp
4ecf269cf8d492df9a1e5c8b52658a2b531bb18cb7739045229707fa3d8c76b6  yt-dlp.exe
e9065841a8226d36bce46b0746d2ab073641c4a2ff6ae251745cea902fb00f99  ffmpeg-master-latest-linuxarm64-gpl.tar.xz
09a92f9c78ae8f6215631156dd5585f038aa81f9e20d185d6f8a7dcfe925e17f  deno-aarch64-apple-darwin.zip
`

func TestSumFor(t *testing.T) {
	got, err := sumFor(sums, "yt-dlp.exe")
	if err != nil || got != "4ecf269cf8d492df9a1e5c8b52658a2b531bb18cb7739045229707fa3d8c76b6" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := sumFor(sums, "yt-dlp_linux"); err == nil {
		t.Fatal("a missing file must be an error, not an empty sum")
	}
	if _, err := sumFor("nothex  yt-dlp\n", "yt-dlp"); err == nil {
		t.Fatal("garbage must not pass")
	}
}

func TestAssetsForThisSystem(t *testing.T) {
	if _, err := ytdlpAsset(); err != nil {
		t.Fatal(err)
	}
	if _, err := denoAsset(); err != nil {
		t.Fatal(err)
	}
}

func writeZip(t *testing.T, p string, files map[string]string) {
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
}

func TestUnzipRefusesEscape(t *testing.T) {
	dir := t.TempDir()
	z := filepath.Join(dir, "a.zip")
	writeZip(t, z, map[string]string{"../evil": "x"})
	if err := unzip(z, filepath.Join(dir, "out")); err == nil {
		t.Fatal("a path that leaves the folder must be refused")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil")); err == nil {
		t.Fatal("the file got out")
	}
}

func TestUnzipAndFind(t *testing.T) {
	dir := t.TempDir()
	z := filepath.Join(dir, "a.zip")
	writeZip(t, z, map[string]string{"ffmpeg-x/bin/ffmpeg": "1", "ffmpeg-x/bin/ffprobe": "2"})
	out := filepath.Join(dir, "out")
	if err := unzip(z, out); err != nil {
		t.Fatal(err)
	}
	if p := findFile(out, "ffprobe"); p == "" {
		t.Fatal("not found")
	}
}

func TestSwapKeepsOldOnFailure(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "deno")
	os.WriteFile(dst, []byte("old"), 0o755)
	if err := swap(filepath.Join(dir, "missing"), dst); err == nil {
		t.Fatal("expected an error")
	}
	if b, _ := os.ReadFile(dst); string(b) != "old" {
		t.Fatal("the old file must stay when the new one cannot be put in place")
	}
	nw := filepath.Join(dir, "new")
	os.WriteFile(nw, []byte("new"), 0o755)
	if err := swap(nw, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "new" {
		t.Fatal("not replaced")
	}
}
