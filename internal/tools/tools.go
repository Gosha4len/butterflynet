// Package tools downloads yt-dlp, deno and ffmpeg from their official release pages and checks
// each file against the SHA-256 sums the authors publish next to it. It always takes the latest
// release, so an install made years from now gets tools that still work with the sites.
//
// Sources:
//
//	yt-dlp  github.com/yt-dlp/yt-dlp        releases, SHA2-256SUMS
//	deno    github.com/denoland/deno        releases, <asset>.sha256sum
//	ffmpeg  Linux, Windows: github.com/yt-dlp/FFmpeg-Builds (tag "latest"), checksums.sha256
//	        macOS: ffmpeg.martin-riedl.de (Intel and Apple Silicon), <file>.sha256
//	        Linux: an ffmpeg already installed by the system is used as is
package tools

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
)

const maxDownload = 400 << 20

// Progress gets the tool name and the bytes done and total (total may be 0 when unknown).
type Progress func(tool string, done, total int64)

// State is what is installed now; it is kept in tools/versions.json.
type State struct {
	YtDlp      string `json:"yt_dlp"`      // release tag
	YtDlpExe   string `json:"yt_dlp_exe"`  // full path of the program inside the unpacked folder
	Deno       string `json:"deno"`        // release tag
	FFmpeg     string `json:"ffmpeg"`      // sha256 of the archive, or "system"
	FFmpegPath string `json:"ffmpeg_path"` // full path
	CheckedAt  int64  `json:"checked_at"`  // unix time of the last update check
}

func stateFile(l config.Layout) string { return filepath.Join(l.Bin(), "versions.json") }

func Load(l config.Layout) State {
	var s State
	if data, err := os.ReadFile(stateFile(l)); err == nil {
		json.Unmarshal(data, &s)
	}
	return s
}

func save(l config.Layout, s State) error {
	data, _ := json.MarshalIndent(s, "", "  ")
	tmp := stateFile(l) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, stateFile(l))
}

var client = &http.Client{Timeout: 30 * time.Minute}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// ---------- what to download for this system ----------

func ytdlpAsset() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "yt-dlp_linux.zip", nil
	case "linux/arm64":
		return "yt-dlp_linux_aarch64.zip", nil
	case "linux/arm":
		return "yt-dlp_linux_armv7l.zip", nil
	case "darwin/amd64", "darwin/arm64":
		return "yt-dlp_macos.zip", nil
	case "windows/amd64":
		return "yt-dlp_win.zip", nil
	case "windows/arm64":
		return "yt-dlp_win_arm64.zip", nil
	}
	return "", fmt.Errorf("yt-dlp has no build for %s/%s", runtime.GOOS, runtime.GOARCH)
}

func denoAsset() (string, error) {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	sys := map[string]string{"linux": "unknown-linux-gnu", "darwin": "apple-darwin", "windows": "pc-windows-msvc"}[runtime.GOOS]
	if arch == "" || sys == "" {
		return "", fmt.Errorf("deno has no build for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	return "deno-" + arch + "-" + sys + ".zip", nil
}

func ffmpegAsset() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "ffmpeg-master-latest-linux64-gpl.tar.xz", nil
	case "linux/arm64":
		return "ffmpeg-master-latest-linuxarm64-gpl.tar.xz", nil
	case "windows/amd64":
		return "ffmpeg-master-latest-win64-gpl.zip", nil
	case "windows/arm64":
		return "ffmpeg-master-latest-winarm64-gpl.zip", nil
	}
	return "", fmt.Errorf("no ffmpeg build for %s/%s", runtime.GOOS, runtime.GOARCH)
}

// ---------- network ----------

func get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "butterflynet-installer")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return resp, nil
}

func getText(ctx context.Context, u string) (string, error) {
	resp, err := get(ctx, u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(data), err
}

// latestTag asks GitHub which tag "latest" is, from the redirect of /releases/latest (no API limits).
func latestTag(ctx context.Context, repo string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://github.com/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	noFollow := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	i := strings.LastIndex(loc, "/tag/")
	if i < 0 {
		return "", fmt.Errorf("%s: cannot find the latest release", repo)
	}
	return loc[i+5:], nil
}

// sumFor finds the sum for a file name in a "<hex>  <name>" list.
func sumFor(list, name string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(list))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			if _, err := hex.DecodeString(f[0]); err == nil {
				return strings.ToLower(f[0]), nil
			}
		}
	}
	return "", fmt.Errorf("no checksum for %s", name)
}

// fetch downloads u into dir and checks it against want (sha256 hex). Returns the file path.
func fetch(ctx context.Context, u, dir, want, tool string, prog Progress) (string, error) {
	resp, err := get(ctx, u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.ContentLength > maxDownload {
		return "", fmt.Errorf("%s: the file is too large", tool)
	}
	f, err := os.CreateTemp(dir, "dl-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var done int64
	buf := make([]byte, 256<<10)
	r := io.LimitReader(resp.Body, maxDownload+1)
	last := time.Time{}
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			f.Write(buf[:n])
			h.Write(buf[:n])
			done += int64(n)
			if prog != nil && time.Since(last) > 150*time.Millisecond {
				prog(tool, done, resp.ContentLength)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(f.Name())
			return "", rerr
		}
	}
	f.Close()
	if prog != nil {
		prog(tool, done, done)
	}
	if done > maxDownload {
		os.Remove(f.Name())
		return "", fmt.Errorf("%s: the file is too large", tool)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		os.Remove(f.Name())
		return "", fmt.Errorf("%s: checksum does not match (the file was damaged or replaced), nothing installed", tool)
	}
	return f.Name(), nil
}

// ---------- unpacking ----------

// unzip unpacks into dst, refusing paths that leave it.
func unzip(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	root, _ := filepath.Abs(dst)
	for _, f := range zr.File {
		p := filepath.Join(root, filepath.FromSlash(f.Name))
		if p != root && !strings.HasPrefix(p, root+string(os.PathSeparator)) {
			return fmt.Errorf("bad path in archive: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue // no links from archives
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, io.LimitReader(rc, maxDownload))
		rc.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// findFile looks for a file by name anywhere under dir.
func findFile(dir, name string) string {
	var found string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == name && found == "" {
			found = p
		}
		return nil
	})
	return found
}

// swap puts a freshly unpacked folder or file in place of the old one, keeping the old one until it works.
func swap(newPath, dst string) error {
	old := dst + ".old"
	os.RemoveAll(old)
	if _, err := os.Stat(dst); err == nil {
		if err := os.Rename(dst, old); err != nil {
			return err
		}
	}
	if err := os.Rename(newPath, dst); err != nil {
		os.Rename(old, dst)
		return err
	}
	os.RemoveAll(old)
	return nil
}

func runs(ctx context.Context, bin string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s does not start: %v %s", filepath.Base(bin), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ---------- each tool ----------

func installYtDlp(ctx context.Context, l config.Layout, st *State, force bool, prog Progress) error {
	asset, err := ytdlpAsset()
	if err != nil {
		return err
	}
	tag, err := latestTag(ctx, "yt-dlp/yt-dlp")
	if err != nil {
		return err
	}
	if !force && tag == st.YtDlp && fileExists(st.YtDlpExe) {
		return nil
	}
	base := "https://github.com/yt-dlp/yt-dlp/releases/download/" + url.PathEscape(tag) + "/"
	sums, err := getText(ctx, base+"SHA2-256SUMS")
	if err != nil {
		return err
	}
	want, err := sumFor(sums, asset)
	if err != nil {
		return err
	}
	file, err := fetch(ctx, base+asset, l.Bin(), want, "yt-dlp", prog)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	tmp, err := os.MkdirTemp(l.Bin(), "yt-dlp-new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := unzip(file, tmp); err != nil {
		return err
	}
	name := strings.TrimSuffix(asset, ".zip")
	if runtime.GOOS == "windows" {
		name = "yt-dlp.exe"
	}
	if findFile(tmp, name) == "" { // the name inside the archive may change one day
		entries, _ := os.ReadDir(tmp)
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), "yt-dlp") {
				name = e.Name()
			}
		}
	}
	if !fileExists(filepath.Join(tmp, name)) {
		return errors.New("yt-dlp: the program is not in the archive")
	}
	if err := runs(ctx, filepath.Join(tmp, name), "--version"); err != nil {
		return err
	}
	dst := filepath.Join(l.Bin(), "yt-dlp")
	if err := swap(tmp, dst); err != nil {
		return err
	}
	st.YtDlp, st.YtDlpExe = tag, filepath.Join(dst, name)
	return nil
}

func installDeno(ctx context.Context, l config.Layout, st *State, force bool, prog Progress) error {
	asset, err := denoAsset()
	if err != nil {
		return err
	}
	tag, err := latestTag(ctx, "denoland/deno")
	if err != nil {
		return err
	}
	dst := l.Tool("deno")
	if !force && tag == st.Deno && fileExists(dst) {
		return nil
	}
	base := "https://github.com/denoland/deno/releases/download/" + url.PathEscape(tag) + "/"
	sum, err := getText(ctx, base+asset+".sha256sum")
	if err != nil {
		return err
	}
	want, err := sumFor(sum, asset)
	if err != nil {
		return err
	}
	file, err := fetch(ctx, base+asset, l.Bin(), want, "deno", prog)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	tmp, err := os.MkdirTemp(l.Bin(), "deno-new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := unzip(file, tmp); err != nil {
		return err
	}
	bin := findFile(tmp, exe("deno"))
	if bin == "" {
		return errors.New("deno: the program is not in the archive")
	}
	os.Chmod(bin, 0o755)
	if err := runs(ctx, bin, "--version"); err != nil {
		return err
	}
	if err := swap(bin, dst); err != nil {
		return err
	}
	st.Deno = tag
	return nil
}

func installFFmpeg(ctx context.Context, l config.Layout, st *State, force bool, prog Progress) error {
	if runtime.GOOS == "linux" {
		if p, err := exec.LookPath("ffmpeg"); err == nil {
			if _, err := exec.LookPath("ffprobe"); err == nil {
				st.FFmpeg, st.FFmpegPath = "system", p
				return nil
			}
		}
	}
	if runtime.GOOS == "darwin" {
		return installFFmpegMac(ctx, l, st, force, prog)
	}
	asset, err := ffmpegAsset()
	if err != nil {
		return err
	}
	base := "https://github.com/yt-dlp/FFmpeg-Builds/releases/download/latest/"
	sums, err := getText(ctx, base+"checksums.sha256")
	if err != nil {
		return err
	}
	want, err := sumFor(sums, asset)
	if err != nil {
		return err
	}
	if !force && want == st.FFmpeg && fileExists(l.Tool("ffmpeg")) {
		return nil
	}
	file, err := fetch(ctx, base+asset, l.Bin(), want, "ffmpeg", prog)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	tmp, err := os.MkdirTemp(l.Bin(), "ffmpeg-new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if strings.HasSuffix(asset, ".tar.xz") {
		// Go has no xz unpacker in its standard library; every Linux with tar and xz can do it.
		if _, err := exec.LookPath("xz"); err != nil {
			return errors.New("ffmpeg: install ffmpeg with your package manager (for example: sudo apt install ffmpeg), or install xz-utils and run again")
		}
		out, err := exec.CommandContext(ctx, "tar", "-xJf", file, "-C", tmp, "--no-same-owner").CombinedOutput()
		if err != nil {
			return fmt.Errorf("ffmpeg: unpack: %v %s", err, out)
		}
	} else if err := unzip(file, tmp); err != nil {
		return err
	}
	if err := placeFFmpeg(ctx, l, tmp); err != nil {
		return err
	}
	st.FFmpeg, st.FFmpegPath = want, l.Tool("ffmpeg")
	return nil
}

func placeFFmpeg(ctx context.Context, l config.Layout, tmp string) error {
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		bin := findFile(tmp, exe(name))
		if bin == "" {
			return fmt.Errorf("%s is not in the archive", name)
		}
		os.Chmod(bin, 0o755)
		if err := runs(ctx, bin, "-version"); err != nil {
			return err
		}
		if err := swap(bin, l.Tool(name)); err != nil {
			return err
		}
	}
	return nil
}

// installFFmpegMac: ffmpeg.martin-riedl.de sends /redirect/latest/... to the current build folder;
// the sum lies next to each file in that folder.
func installFFmpegMac(ctx context.Context, l config.Layout, st *State, force bool, prog Progress) error {
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		return errors.New("no ffmpeg build for this Mac")
	}
	start := "https://ffmpeg.martin-riedl.de/redirect/latest/macos/" + arch + "/release/ffmpeg.zip"
	req, err := http.NewRequestWithContext(ctx, "HEAD", start, nil)
	if err != nil {
		return err
	}
	noFollow := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" || !strings.HasPrefix(loc, "/download/macos/"+arch+"/") {
		return errors.New("ffmpeg: cannot find the latest macOS build")
	}
	folder := "https://ffmpeg.martin-riedl.de" + path.Dir(loc) + "/"
	if !force && folder == st.FFmpeg && fileExists(l.Tool("ffmpeg")) {
		return nil
	}
	tmp, err := os.MkdirTemp(l.Bin(), "ffmpeg-new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		sum, err := getText(ctx, folder+name+".zip.sha256")
		if err != nil {
			return err
		}
		want, err := sumFor(sum, name+".zip")
		if err != nil {
			return err
		}
		file, err := fetch(ctx, folder+name+".zip", l.Bin(), want, name, prog)
		if err != nil {
			return err
		}
		err = unzip(file, tmp)
		os.Remove(file)
		if err != nil {
			return err
		}
	}
	if err := placeFFmpeg(ctx, l, tmp); err != nil {
		return err
	}
	st.FFmpeg, st.FFmpegPath = folder, l.Tool("ffmpeg")
	return nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ---------- public ----------

// Step names, in the order they run.
var Names = []string{"yt-dlp", "deno", "ffmpeg"}

// Install gets every tool (only what changed, unless force) and saves the state.
// done is called after each tool with its error (nil = ready).
func Install(ctx context.Context, l config.Layout, force bool, prog Progress, done func(tool string, err error)) error {
	if err := os.MkdirAll(l.Bin(), 0o755); err != nil {
		return err
	}
	st := Load(l)
	steps := []func(context.Context, config.Layout, *State, bool, Progress) error{installYtDlp, installDeno, installFFmpeg}
	var firstErr error
	for i, f := range steps {
		err := f(ctx, l, &st, force, prog)
		if done != nil {
			done(Names[i], err)
		}
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", Names[i], err)
		}
	}
	st.CheckedAt = time.Now().Unix()
	if err := save(l, st); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// UpdateQuick is what the bot runs by itself once a week: yt-dlp and deno only.
func UpdateQuick(ctx context.Context, l config.Layout) (changed bool, err error) {
	st := Load(l)
	before := st
	if err = installYtDlp(ctx, l, &st, false, nil); err == nil {
		err = installDeno(ctx, l, &st, false, nil)
	}
	st.CheckedAt = time.Now().Unix()
	if serr := save(l, st); serr != nil && err == nil {
		err = serr
	}
	return st.YtDlp != before.YtDlp || st.Deno != before.Deno, err
}

// Ready says whether everything is in place (for diagnostics).
func Ready(l config.Layout) map[string]bool {
	st := Load(l)
	return map[string]bool{
		"yt-dlp": fileExists(st.YtDlpExe),
		"deno":   fileExists(l.Tool("deno")),
		"ffmpeg": fileExists(st.FFmpegPath),
	}
}
