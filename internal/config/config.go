// Package config: where butterflyNET keeps its files on each system, and the bot settings.
//
// Layouts:
//
//	Linux as root  - program /opt/butterflynet, token /etc/butterflynet/token, settings and tools /var/lib/butterflynet, cache /var/cache/butterflynet
//	macOS          - ~/Library/Application Support/butterflyNET, ~/Library/Caches/butterflyNET
//	Windows        - %ProgramData%\butterflyNET (cache inside it)
package config

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Where people write: a question or something private, a fault or an idea.
const (
	Mail   = "net@gosha4len.com"
	Issues = "https://github.com/Gosha4len/butterflynet/issues"
)

// Layout says where things are for one install.
type Layout struct {
	System bool   // Linux: system-wide install (systemd)
	App    string // the program itself and downloaded tools (bin/)
	Etc    string // token (read-only for the bot)
	State  string // settings the bot can change (settings.json)
	Cache  string // temporary downloads
}

// Bin holds yt-dlp, deno and ffmpeg. It sits in State so the bot itself can update yt-dlp
// (on Linux the bot runs as a throwaway user that can write only there).
func (l Layout) Bin() string          { return filepath.Join(l.State, "tools") }
func (l Layout) TokenFile() string    { return filepath.Join(l.Etc, "token") }
func (l Layout) KeyFile() string      { return filepath.Join(l.Etc, "appkey") } // может не быть
func (l Layout) SettingsFile() string { return filepath.Join(l.State, "settings.json") }
func (l Layout) Exe() string {
	name := "butterflynet"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(l.App, name)
}

// Tool returns the full path of a downloaded single-file tool (deno, ffmpeg, ffprobe).
func (l Layout) Tool(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(l.Bin(), name)
}

// Detect picks the layout for this system and user.
func Detect() (Layout, error) {
	switch runtime.GOOS {
	case "linux":
		// one system-wide install, run by systemd as the "butterflynet" user without any rights
		return Layout{System: true, App: "/opt/butterflynet", Etc: "/etc/butterflynet", State: "/var/lib/butterflynet", Cache: "/var/cache/butterflynet"}, nil
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return Layout{}, err
		}
		app := filepath.Join(home, "Library", "Application Support", "butterflyNET")
		return Layout{App: app, Etc: app, State: app, Cache: filepath.Join(home, "Library", "Caches", "butterflyNET")}, nil
	case "windows":
		// ProgramData: the bot runs at startup as LOCAL SERVICE, without anyone logged in
		base := os.Getenv("ProgramData")
		if base == "" {
			base = `C:\ProgramData`
		}
		return Home(filepath.Join(base, "butterflyNET")), nil
	}
	return Layout{}, errors.New("this system is not supported: " + runtime.GOOS)
}

// Home puts everything in one folder (Windows, and "butterflynet run --home DIR").
func Home(dir string) Layout {
	return Layout{App: dir, Etc: dir, State: dir, Cache: filepath.Join(dir, "cache")}
}

// FromEnv: the service passes paths to the bot (systemd gives STATE_DIRECTORY, CACHE_DIRECTORY, CREDENTIALS_DIRECTORY).
func FromEnv(l Layout) Layout {
	if v := os.Getenv("STATE_DIRECTORY"); v != "" {
		l.State = v
	}
	if v := os.Getenv("CACHE_DIRECTORY"); v != "" {
		l.Cache = v
	}
	if v := os.Getenv("CREDENTIALS_DIRECTORY"); v != "" {
		l.Etc = v
	}
	if v := os.Getenv("BUTTERFLYNET_APP"); v != "" {
		l.App = v
	}
	return l
}

// Who may use the bot.
const (
	AccessOwner = "owner" // only the owner
	AccessList  = "list"  // the owner and the people in the list
	AccessAll   = "all"   // anyone who finds the bot
)

// Person is someone the owner let in, with the owner's own note about who it is.
type Person struct {
	ID    int64  `json:"id"`
	Note  string `json:"note"`
	No    int    `json:"no,omitempty"`    // номер в списке, у каждого свой навсегда
	Until int64  `json:"until,omitempty"` // до какого времени есть доступ, 0 - навсегда
}

// Settings are what the owner can change from Telegram (/settings).
type Settings struct {
	Lang       string           `json:"lang"`   // ru | en
	Owner      int64            `json:"owner"`  // Telegram ID of the owner
	Access     string           `json:"access"` // owner | list | all
	People     []Person         `json:"people"`
	Langs      map[int64]string `json:"langs,omitempty"`   // язык, который человек выбрал сам
	LastNo     int              `json:"last_no,omitempty"` // последний выданный номер
	Invites    []Invite         `json:"invites,omitempty"`
	Allowed    []int64          `json:"allowed,omitempty"` // old format, moved into People when loaded
	BotAPIURL  string           `json:"bot_api_url,omitempty"`
	MaxP       int              `json:"max_p,omitempty"`
	MaxJobs    int              `json:"max_jobs,omitempty"`
	MaxItems   int              `json:"max_items,omitempty"`
	SpotifyMax int              `json:"spotify_max,omitempty"`
	KeepHours  int              `json:"keep_hours,omitempty"` // сколько хранить большие файлы, 0 - не хранить

	// Кнопка «Выбрать из контактов» у хозяина: номер сообщения с ней, -1 - точно убрана,
	// 0 - неизвестно (настройки от версии, которая этого не помнила).
	Pick int64 `json:"pick,omitempty"`
}

func (s *Settings) Defaults() {
	if s.Lang != "en" {
		s.Lang = "ru"
	}
	for _, id := range s.Allowed {
		s.AddPerson(id, "")
	}
	s.Allowed = nil
	s.numberPeople()
	switch s.Access {
	case AccessOwner, AccessList, AccessAll:
	default:
		s.Access = AccessOwner
		if len(s.People) > 0 {
			s.Access = AccessList
		}
	}
	if s.MaxP <= 0 {
		s.MaxP = 1080
	}
	if s.MaxJobs <= 0 {
		s.MaxJobs = 2
	}
	if s.MaxItems <= 0 {
		s.MaxItems = 10
	}
	s.KeepHours = min(max(s.KeepHours, 0), KeepMax)
	if s.SpotifyMax <= 0 {
		s.SpotifyMax = 50
	}
}

// Can tells whether this Telegram user may use the bot.
func (s *Settings) Can(id int64) bool {
	if id == 0 {
		return false
	}
	if id == s.Owner || s.Access == AccessAll {
		return true
	}
	if s.Access == AccessList {
		for _, p := range s.People {
			if p.ID == id && p.Active(time.Now()) {
				return true
			}
		}
	}
	return false
}

// AddPerson adds someone or updates the note of someone already there. false = it is the owner or a bad ID.
func (s *Settings) AddPerson(id int64, note string) bool {
	if id <= 0 || id == s.Owner {
		return false
	}
	for i := range s.People {
		if s.People[i].ID == id {
			if note != "" {
				s.People[i].Note = note
			}
			return true
		}
	}
	s.People = append(s.People, Person{ID: id, Note: note, No: s.nextNo()})
	return true
}

func (s *Settings) RemovePerson(id int64) {
	out := s.People[:0]
	for _, p := range s.People {
		if p.ID != id {
			out = append(out, p)
		}
	}
	s.People = out
	delete(s.Langs, id)
	s.Invites = slices.Clone(s.Invites)
	for k, inv := range s.Invites {
		if i := slices.Index(inv.By, id); i >= 0 { // место по ссылке остаётся занятым, а чьё оно - забываем
			s.Invites[k].By = slices.Clone(inv.By)
			s.Invites[k].By[i] = 0
		}
	}
}

// ParsePerson reads "123456789 Mom" (ID, then a note). The note may be empty.
func ParsePerson(line string) (Person, bool) {
	f := strings.Fields(line)
	if len(f) == 0 {
		return Person{}, false
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(f[0], "id"), 10, 64)
	if err != nil || id <= 0 {
		return Person{}, false
	}
	note := strings.Join(f[1:], " ")
	if r := []rune(note); len(r) > 60 {
		note = string(r[:60])
	}
	return Person{ID: id, Note: note}, true
}

func LoadSettings(path string) (*Settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	s.Defaults()
	return &s, nil
}

// SaveSettings writes atomically (temp file, then rename), readable only by the owner of the file.
func SaveSettings(path string, s *Settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ReadToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	t := strings.TrimSpace(string(data))
	t = strings.TrimPrefix(t, "BOT_TOKEN=")
	if !LooksLikeToken(t) {
		return "", errors.New("token file does not look like a bot token")
	}
	return t, nil
}

func WriteToken(path, token string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(token+"\n"), 0o600)
}

// AppKey - ключ приложения с my.telegram.org. С ним бот шлёт файлы до 2000 МБ целиком, без него частями.
type AppKey struct {
	ID   int
	Hash string
}

// ParseAppKey: номер приложения (цифры) и api_hash (32 знака 0-9a-f).
func ParseAppKey(id, hash string) (AppKey, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 32)
	hash = strings.ToLower(strings.TrimSpace(hash))
	raw, herr := hex.DecodeString(hash)
	if err != nil || n <= 0 || herr != nil || len(raw) != 16 {
		return AppKey{}, false
	}
	return AppKey{int(n), hash}, true
}

func ReadAppKey(path string) (AppKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return AppKey{}, err
	}
	id, hash, _ := strings.Cut(strings.TrimSpace(string(data)), ":")
	k, ok := ParseAppKey(id, hash)
	if !ok {
		return AppKey{}, errors.New("the app key file is damaged")
	}
	return k, nil
}

func WriteAppKey(path string, k AppKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strconv.Itoa(k.ID)+":"+k.Hash+"\n"), 0o600)
}

// LooksLikeToken: 123456789:AA... (digits, colon, 30+ url-safe chars).
func LooksLikeToken(t string) bool {
	id, rest, ok := strings.Cut(t, ":")
	if !ok || len(id) < 5 || len(rest) < 30 {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	for _, r := range rest {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
