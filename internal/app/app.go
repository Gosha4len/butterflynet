// Package app holds what the installer does, without the screen: install, update, change the token,
// remove, diagnostics. The screen (package ui) only asks questions and shows the steps.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
	"github.com/Gosha4len/butterflynet/internal/service"
	"github.com/Gosha4len/butterflynet/internal/setup"
	"github.com/Gosha4len/butterflynet/internal/tools"
	"github.com/Gosha4len/butterflynet/internal/whole"
)

// Version is set at build time: -ldflags "-X github.com/Gosha4len/butterflynet/internal/app.Version=v1.0.0".
var Version = "dev"

type State int

const (
	Waiting State = iota
	Running
	Done
	Skipped
	Failed
)

// Step is one line on the progress screen.
type Step struct {
	ID     string
	RU, EN string
	State  State
	Note   string // e.g. "37% of 98 MB" or the error
	NoteEN string // the note in English when it is words, not numbers (Note is then Russian)
}

// Event goes to the screen while work runs.
type Event struct {
	Index int
	Step  Step
}

// Plan is what to install, gathered by the screen.
type Plan struct {
	Lang  string
	Token string
	Bot   *setup.BotInfo
	Owner *setup.Person
	// who may use the bot: config.AccessOwner, AccessList or AccessAll, and the people with notes
	Access string
	People []config.Person
	Keep   int // hours to keep big files, 0 = do not keep
}

func Layout() (config.Layout, error) { return config.Detect() }

// Installed says whether butterflyNET is already set up here.
func Installed(l config.Layout) bool {
	_, err := os.Stat(l.SettingsFile())
	return err == nil || service.Installed()
}

// InstalledVersion asks the installed program for its version ("" if it does not answer).
func InstalledVersion(l config.Layout) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, l.Exe(), "version").Output()
	if err != nil {
		return ""
	}
	if f := strings.Fields(string(out)); len(f) >= 2 && f[0] == "butterflyNET" {
		return f[1]
	}
	return ""
}

// CheckNet: can we reach Telegram and GitHub at all?
func CheckNet(ctx context.Context) error {
	for _, host := range []string{"api.telegram.org:443", "github.com:443"} {
		d := net.Dialer{Timeout: 8 * time.Second}
		c, err := d.DialContext(ctx, "tcp", host)
		if err != nil {
			return fmt.Errorf("no connection to %s", host)
		}
		c.Close()
	}
	return nil
}

// sameProgram: the installed program is byte for byte this one.
func sameProgram(l config.Layout) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	a, err1 := fileSum(self)
	b, err2 := fileSum(l.Exe())
	return err1 == nil && err2 == nil && a == b
}

func fileSum(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// RestartSteps / Restart: the menu item that restarts the bot without changing anything.
func RestartSteps() []Step {
	return []Step{
		{ID: "restart", RU: "Перезапустить бота", EN: "Restart the bot"},
		{ID: "check", RU: "Проверка: бот запустился", EN: "Check: the bot started"},
	}
}

func Restart(l config.Layout, emit func(Event)) error {
	r := &runner{steps: RestartSteps(), emit: emit}
	if err := r.do(0, service.Restart); err != nil {
		return err
	}
	return r.do(1, func() error { return waitRunning(l) })
}

// waitRunning: the bot is still running after a few seconds = it did not crash at start.
func waitRunning(l config.Layout) error {
	for i := 0; i < 15; i++ {
		time.Sleep(time.Second)
		if service.Running() && i >= 4 {
			return nil
		}
	}
	if logs := service.Logs(l, 5); logs != "" {
		return errors.New(logs)
	}
	return errors.New("the bot did not start")
}

// copySelf puts this very program into the install folder (on update too).
func copySelf(l config.Layout) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, _ = filepath.EvalSymlinks(self)
	dst := l.Exe()
	if abs, _ := filepath.Abs(dst); abs == self {
		return nil
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	out.Close()
	if runtime.GOOS == "windows" {
		os.Remove(dst + ".old")
		os.Rename(dst, dst+".old") // a running .exe can be renamed, not overwritten
	}
	return os.Rename(tmp, dst)
}

type runner struct {
	steps []Step
	emit  func(Event)
}

func (r *runner) set(i int, st State, note string) {
	r.steps[i].State, r.steps[i].Note, r.steps[i].NoteEN = st, note, ""
	if r.emit != nil {
		r.emit(Event{i, r.steps[i]})
	}
}

// say marks step i done with a note in both languages.
func (r *runner) say(i int, st State, ru, en string) {
	r.steps[i].State, r.steps[i].Note, r.steps[i].NoteEN = st, ru, en
	if r.emit != nil {
		r.emit(Event{i, r.steps[i]})
	}
}

// do runs step i; a failed step stops everything after it.
func (r *runner) do(i int, f func() error) error {
	r.set(i, Running, "")
	if err := f(); err != nil {
		r.set(i, Failed, err.Error())
		return err
	}
	if r.steps[i].State == Running {
		r.set(i, Done, "")
	}
	return nil
}

func toolProgress(r *runner, idx map[string]int) tools.Progress {
	return func(tool string, done, total int64) {
		i, ok := idx[tool]
		if !ok {
			i = idx["ffmpeg"]
		}
		note := fmt.Sprintf("%.0f MB", float64(done)/1e6)
		if total > 0 {
			note = fmt.Sprintf("%d%% · %.0f MB", done*100/total, float64(total)/1e6)
		}
		r.steps[i].Note = note
		if r.emit != nil {
			r.emit(Event{i, r.steps[i]})
		}
	}
}

// InstallSteps are shown before the work starts.
func InstallSteps(update bool) []Step {
	s := []Step{
		{ID: "prepare", RU: "Папки и пользователь для бота", EN: "Folders and a user for the bot"},
		{ID: "self", RU: "Программа butterflyNET", EN: "The butterflyNET program"},
		{ID: "yt-dlp", RU: "yt-dlp (скачивает с сайтов)", EN: "yt-dlp (downloads from sites)"},
		{ID: "deno", RU: "deno (нужен yt-dlp для YouTube)", EN: "deno (yt-dlp needs it for YouTube)"},
		{ID: "ffmpeg", RU: "ffmpeg (склеивает видео и звук, делает MP3)", EN: "ffmpeg (joins video and audio, makes MP3)"},
		{ID: "settings", RU: "Токен и настройки", EN: "Token and settings"},
		{ID: "service", RU: "Автозапуск вместе с компьютером", EN: "Start together with the computer"},
		{ID: "check", RU: "Проверка: бот запустился", EN: "Check: the bot started"},
	}
	if update {
		s[5] = Step{ID: "settings", RU: "Настройки (остаются как были)", EN: "Settings (kept as they are)"}
	}
	return s
}

// Install does a fresh install (plan filled) or an update (plan nil: token and settings are kept).
// An update touches only what changed: the same program is not copied again, tools of the latest
// version are not downloaded again, and if nothing changed the running bot is not restarted.
// restarted says whether the bot was (re)started.
func Install(ctx context.Context, l config.Layout, p *Plan, emit func(Event)) (restarted bool, err error) {
	update := p == nil
	r := &runner{steps: InstallSteps(update), emit: emit}
	if err := r.do(0, func() error { return service.Prepare(l) }); err != nil {
		return false, err
	}
	progSame := update && sameProgram(l)
	if progSame {
		r.say(1, Done, Version+", без изменений", Version+", unchanged")
	} else if err := r.do(1, func() error {
		if update || service.Installed() {
			service.Stop()
		}
		return copySelf(l)
	}); err != nil {
		return false, err
	}
	before := tools.Load(l)
	idx := map[string]int{"yt-dlp": 2, "deno": 3, "ffmpeg": 4, "ffprobe": 4}
	var toolErr error
	for _, i := range []int{2, 3, 4} {
		r.set(i, Running, "")
	}
	tools.Install(ctx, l, false, toolProgress(r, idx), func(tool string, err error) {
		i := idx[tool]
		if err != nil {
			r.set(i, Failed, err.Error())
			if toolErr == nil {
				toolErr = err
			}
			return
		}
		r.set(i, Done, versionNote(l, tool))
	})
	if toolErr != nil {
		return false, toolErr
	}
	after := tools.Load(l)
	toolsSame := before.YtDlp == after.YtDlp && before.Deno == after.Deno && before.FFmpeg == after.FFmpeg &&
		before.YtDlpExe == after.YtDlpExe && before.FFmpegPath == after.FFmpegPath
	if err := r.do(5, func() error {
		if update {
			if _, err := config.LoadSettings(l.SettingsFile()); err != nil {
				return errors.New("no settings from the old install: choose Install instead of Update")
			}
			return nil
		}
		if err := config.WriteToken(l.TokenFile(), p.Token); err != nil {
			return err
		}
		s := &config.Settings{Lang: p.Lang, Owner: p.Owner.ID, Access: p.Access, KeepHours: p.Keep}
		if old, err := config.LoadSettings(l.SettingsFile()); err == nil {
			s.People, s.MaxP, s.BotAPIURL, s.Langs, s.Invites, s.LastNo, s.Pick = old.People, old.MaxP, old.BotAPIURL, old.Langs, old.Invites, old.LastNo, old.Pick // a reinstall keeps the people list
		}
		for _, x := range p.People {
			s.AddPerson(x.ID, x.Note)
		}
		s.Defaults()
		return config.SaveSettings(l.SettingsFile(), s)
	}); err != nil {
		return false, err
	}
	if !update {
		setup.Profile(ctx, p.Token, "", "", p.Lang) // descriptions only; the name stays as made in @BotFather
	}
	if update && progSame && toolsSame && service.UnitCurrent(l) && service.Running() {
		r.say(6, Done, "ничего не изменилось, бота не трогал", "nothing changed, the bot was left alone")
		r.say(7, Done, "работает", "running")
		return false, nil
	}
	if err := r.do(6, func() error {
		if err := service.Own(l); err != nil {
			return err
		}
		return service.Install(l)
	}); err != nil {
		return false, err
	}
	return true, r.do(7, func() error { return waitRunning(l) })
}

func versionNote(l config.Layout, tool string) string {
	st := tools.Load(l)
	switch tool {
	case "yt-dlp":
		return st.YtDlp
	case "deno":
		return st.Deno
	case "ffmpeg":
		if st.FFmpeg == "system" {
			return "system"
		}
	}
	return ""
}

// ChangeToken writes a new token for the same owner and restarts the bot.
func ChangeToken(l config.Layout, token string) error {
	if err := config.WriteToken(l.TokenFile(), token); err != nil {
		return err
	}
	if err := service.Own(l); err != nil {
		return err
	}
	return service.Install(l)
}

// SetAppKey saves the app key for whole big files and restarts the bot.
func SetAppKey(l config.Layout, k config.AppKey) error {
	if err := config.WriteAppKey(l.KeyFile(), k); err != nil {
		return err
	}
	whole.Forget(l.State)
	if err := service.Own(l); err != nil {
		return err
	}
	return service.Install(l)
}

func RemoveSteps() []Step {
	return []Step{
		{ID: "stop", RU: "Остановить бота и убрать автозапуск", EN: "Stop the bot and remove autostart"},
		{ID: "files", RU: "Удалить программы, настройки и токен", EN: "Delete the programs, settings and token"},
	}
}

// Remove takes butterflyNET off this computer. The Telegram bot itself stays in @BotFather.
func Remove(l config.Layout, emit func(Event)) error {
	r := &runner{steps: RemoveSteps(), emit: emit}
	if err := r.do(0, service.Remove); err != nil {
		return err
	}
	return r.do(1, func() error {
		var firstErr error
		seen := map[string]bool{}
		for _, d := range []string{l.Cache, l.State, l.Etc, l.App} {
			if d == "" || seen[d] || d == "/" || len(d) < 8 {
				continue
			}
			seen[d] = true
			if err := os.RemoveAll(d); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	})
}

// Check is one line of diagnostics.
type Check struct {
	RU, EN string
	OK     bool
	Note   string
}

// Doctor looks at everything and changes nothing. It never shows the token.
func Doctor(ctx context.Context, l config.Layout) ([]Check, string) {
	var out []Check
	add := func(ru, en string, ok bool, note string) { out = append(out, Check{ru, en, ok, note}) }
	add("Версия butterflyNET", "butterflyNET version", true, Version+" · "+runtime.GOOS+"/"+runtime.GOARCH)
	add("Автозапуск", "Autostart", service.Installed(), "")
	add("Бот работает", "The bot is running", service.Running(), "")
	st := tools.Load(l)
	ready := tools.Ready(l)
	add("yt-dlp", "yt-dlp", ready["yt-dlp"], st.YtDlp)
	add("deno", "deno", ready["deno"], st.Deno)
	add("ffmpeg", "ffmpeg", ready["ffmpeg"], st.FFmpegPath)
	if st.CheckedAt > 0 {
		add("Последняя проверка обновлений", "Last update check", time.Since(time.Unix(st.CheckedAt, 0)) < 72*time.Hour,
			time.Unix(st.CheckedAt, 0).Format("2006-01-02 15:04"))
	}
	s, err := config.LoadSettings(l.SettingsFile())
	add("Настройки", "Settings", err == nil && s.Owner != 0, "")
	if err == nil {
		mode := map[string][2]string{config.AccessOwner: {"только хозяин", "only the owner"}, config.AccessList: {"хозяин и список", "the owner and the list"}, config.AccessAll: {"все", "everyone"}}[s.Access]
		add("Кто пользуется: "+mode[0], "Who may use it: "+mode[1], true, fmt.Sprintf("%d in the list", len(s.People)))
	}
	token, err := config.ReadToken(l.TokenFile())
	if err != nil {
		add("Токен", "Token", false, "")
	} else if me, err := setup.CheckToken(ctx, token); err != nil {
		add("Токен", "Token", false, err.Error())
	} else {
		add("Токен", "Token", true, "@"+me.Username)
	}
	if _, err := config.ReadAppKey(l.KeyFile()); err == nil {
		add("Большие файлы", "Big files", true, "2000 MB")
	} else {
		add("Большие файлы", "Big files", errors.Is(err, os.ErrNotExist), "50 MB + ✂️")
	}
	add("Связь с Telegram и GitHub", "Connection to Telegram and GitHub", CheckNet(ctx) == nil, "")
	return out, service.Logs(l, 15)
}
