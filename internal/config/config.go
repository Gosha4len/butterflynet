// Package config: where GHM Net keeps its files on each system, and the bot settings.
//
// Layouts:
//
//	Linux as root  - program /opt/ghmnet, token /etc/ghmnet/token, settings and tools /var/lib/ghmnet, cache /var/cache/ghmnet
//	macOS          - ~/Library/Application Support/GHMnet, ~/Library/Caches/GHMnet
//	Windows        - %ProgramData%\GHMnet (cache inside it)
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
func (l Layout) SettingsFile() string { return filepath.Join(l.State, "settings.json") }
func (l Layout) Exe() string {
	name := "ghmnet"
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
		// one system-wide install, run by systemd as the "ghmnet" user without any rights
		return Layout{System: true, App: "/opt/ghmnet", Etc: "/etc/ghmnet", State: "/var/lib/ghmnet", Cache: "/var/cache/ghmnet"}, nil
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return Layout{}, err
		}
		app := filepath.Join(home, "Library", "Application Support", "GHMnet")
		return Layout{App: app, Etc: app, State: app, Cache: filepath.Join(home, "Library", "Caches", "GHMnet")}, nil
	case "windows":
		// ProgramData: the bot runs at startup as LOCAL SERVICE, without anyone logged in
		base := os.Getenv("ProgramData")
		if base == "" {
			base = `C:\ProgramData`
		}
		return Home(filepath.Join(base, "GHMnet")), nil
	}
	return Layout{}, errors.New("this system is not supported: " + runtime.GOOS)
}

// Home puts everything in one folder (Windows, and "ghmnet run --home DIR").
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
	if v := os.Getenv("GHMNET_APP"); v != "" {
		l.App = v
	}
	return l
}

// Settings are what the owner can change from Telegram (/settings).
type Settings struct {
	Lang       string  `json:"lang"`    // ru | en
	Owner      int64   `json:"owner"`   // Telegram ID of the owner
	Allowed    []int64 `json:"allowed"` // other people who may use the bot
	BotAPIURL  string  `json:"bot_api_url,omitempty"`
	MaxP       int     `json:"max_p,omitempty"`
	MaxJobs    int     `json:"max_jobs,omitempty"`
	MaxItems   int     `json:"max_items,omitempty"`
	SpotifyMax int     `json:"spotify_max,omitempty"`
}

func (s *Settings) Defaults() {
	if s.Lang != "en" {
		s.Lang = "ru"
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
	if s.SpotifyMax <= 0 {
		s.SpotifyMax = 50
	}
}

// Can tells whether this Telegram user may use the bot.
func (s *Settings) Can(id int64) bool {
	if id != 0 && id == s.Owner {
		return true
	}
	for _, a := range s.Allowed {
		if a == id {
			return true
		}
	}
	return false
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
