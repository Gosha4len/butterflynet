// Package service starts the bot with the computer and keeps it running.
//
//	Linux   - systemd unit butterflynet.service, own user "butterflynet" without rights, sandboxed
//	macOS   - LaunchAgent (works while you are logged in; turn on automatic login for a headless Mac)
//	Windows - Task Scheduler task "butterflyNET" at startup as LOCAL SERVICE (nobody has to log in)
package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Gosha4len/butterflynet/internal/config"
)

const (
	Name      = "butterflynet"
	unitPath  = "/etc/systemd/system/butterflynet.service"
	macLabel  = "net.ghm.butterflynet"
	winTask   = "butterflyNET"
	linuxUser = "butterflynet"
)

func run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("%s %s: %v %s", name, strings.Join(args, " "), err, s)
	}
	return s, nil
}

// Supported says whether this system can run the bot as a service, and why not.
func Supported() error {
	switch runtime.GOOS {
	case "linux":
		if os.Geteuid() != 0 {
			return errors.New("run it with sudo")
		}
		if _, err := exec.LookPath("systemctl"); err != nil {
			return errors.New("this Linux has no systemd")
		}
	case "darwin":
		if os.Geteuid() == 0 {
			return errors.New("on macOS run it without sudo, as yourself")
		}
	case "windows":
		if _, err := run("net", "session"); err != nil {
			return errors.New("open PowerShell as administrator")
		}
	default:
		return errors.New("this system is not supported")
	}
	return nil
}

// Prepare makes the folders and gives them to the bot user. Called before tools are downloaded.
func Prepare(l config.Layout) error {
	for _, d := range []string{l.App, l.Etc, l.State, l.Bin(), l.Cache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	switch runtime.GOOS {
	case "linux":
		if _, err := run("id", "-u", linuxUser); err != nil {
			args := []string{"--system", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", linuxUser}
			if _, err := exec.LookPath("useradd"); err != nil {
				return errors.New("useradd is missing")
			}
			if _, err := run("useradd", args...); err != nil {
				return err
			}
		}
		os.Chmod(l.Etc, 0o700)
	case "windows":
		// only the system, administrators and the bot account may look inside (the token is there)
		if _, err := run("icacls", l.App, "/inheritance:r", "/grant:r",
			"*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-19:(OI)(CI)M"); err != nil {
			return err
		}
	}
	return nil
}

// Own gives the state and cache folders to the bot user (Linux): the bot writes settings and updates yt-dlp there.
func Own(l config.Layout) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	for _, d := range []string{l.State, l.Cache} {
		if _, err := run("chown", "-R", linuxUser+":"+linuxUser, d); err != nil {
			return err
		}
		os.Chmod(d, 0o750)
	}
	return nil
}

// nameservers reads the DNS servers so the network lock still lets the bot ask them.
func nameservers() []string {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) == 2 && fs[0] == "nameserver" && net.ParseIP(fs[1]) != nil {
			out = append(out, fs[1])
		}
	}
	return out
}

// Unit is the systemd unit. The bot may not reach the home network (only the internet and DNS),
// cannot get new rights and sees the system read-only.
func Unit(l config.Layout) string {
	allow := append([]string{"localhost"}, nameservers()...)
	appKey := "" // systemd не запустит службу, если назвать файл, которого нет
	if _, err := os.Stat(l.KeyFile()); err == nil {
		appKey = "LoadCredential=" + filepath.Base(l.KeyFile()) + ":" + l.KeyFile() + "\n"
	}
	return `[Unit]
Description=butterflyNET - Telegram downloader bot
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=` + linuxUser + `
Group=` + linuxUser + `
ExecStart=` + l.Exe() + ` run
Environment=BUTTERFLYNET_APP=` + l.App + `
Environment=HOME=` + l.Cache + `
Environment=XDG_CACHE_HOME=` + l.Cache + `
Environment=DENO_DIR=` + filepath.Join(l.Cache, "deno") + `
LoadCredential=token:` + l.TokenFile() + "\n" + appKey + `StateDirectory=butterflynet
CacheDirectory=butterflynet
Restart=always
RestartSec=10
TimeoutStopSec=20

NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
ProtectProc=invisible
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
SystemCallArchitectures=native
SystemCallFilter=@system-service
UMask=0077
IPAddressDeny=10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 100.64.0.0/10 fc00::/7 fe80::/10
IPAddressAllow=` + strings.Join(allow, " ") + `
MemoryMax=2G
TasksMax=256

[Install]
WantedBy=multi-user.target
`
}

func plistPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", macLabel+".plist")
}

func macLog() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Logs", "butterflyNET.log")
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func plist(l config.Layout) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + macLabel + `</string>
	<key>ProgramArguments</key>
	<array><string>` + xmlEscape(l.Exe()) + `</string><string>run</string></array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ThrottleInterval</key><integer>10</integer>
	<key>ProcessType</key><string>Background</string>
	<key>StandardOutPath</key><string>` + xmlEscape(macLog()) + `</string>
	<key>StandardErrorPath</key><string>` + xmlEscape(macLog()) + `</string>
</dict>
</plist>
`
}

func uid() string { return strconv.Itoa(os.Getuid()) }

// Install writes the autostart entry and starts the bot (restarts it if it was running).
func Install(l config.Layout) error {
	switch runtime.GOOS {
	case "linux":
		if err := os.WriteFile(unitPath, []byte(Unit(l)), 0o644); err != nil {
			return err
		}
		if _, err := run("systemctl", "daemon-reload"); err != nil {
			return err
		}
		if _, err := run("systemctl", "enable", Name); err != nil {
			return err
		}
		_, err := run("systemctl", "restart", Name)
		return err
	case "darwin":
		run("launchctl", "bootout", "gui/"+uid()+"/"+macLabel)
		os.MkdirAll(filepath.Dir(plistPath()), 0o755)
		os.MkdirAll(filepath.Dir(macLog()), 0o755)
		if err := os.WriteFile(plistPath(), []byte(plist(l)), 0o644); err != nil {
			return err
		}
		_, err := run("launchctl", "bootstrap", "gui/"+uid(), plistPath())
		return err
	case "windows":
		run("schtasks", "/End", "/TN", winTask)
		tr := `"` + l.Exe() + `" run --home "` + l.App + `"`
		if _, err := run("schtasks", "/Create", "/F", "/TN", winTask, "/TR", tr, "/SC", "ONSTART",
			"/RU", `NT AUTHORITY\LOCALSERVICE`, "/DELAY", "0000:30"); err != nil {
			return err
		}
		_, err := run("schtasks", "/Run", "/TN", winTask)
		return err
	}
	return errors.New("not supported")
}

// UnitCurrent: the autostart entry is there and already says what Install would write
// (on Linux the unit file is compared; elsewhere it is enough that the entry exists).
func UnitCurrent(l config.Layout) bool {
	if runtime.GOOS == "linux" {
		old, err := os.ReadFile(unitPath)
		return err == nil && string(old) == Unit(l)
	}
	return Installed()
}

// Restart restarts the running bot without touching its files.
func Restart() error {
	switch runtime.GOOS {
	case "linux":
		_, err := run("systemctl", "restart", Name)
		return err
	case "darwin":
		_, err := run("launchctl", "kickstart", "-k", "gui/"+uid()+"/"+macLabel)
		return err
	case "windows":
		run("schtasks", "/End", "/TN", winTask)
		_, err := run("schtasks", "/Run", "/TN", winTask)
		return err
	}
	return errors.New("not supported")
}

func Stop() {
	switch runtime.GOOS {
	case "linux":
		run("systemctl", "stop", Name)
	case "darwin":
		run("launchctl", "bootout", "gui/"+uid()+"/"+macLabel)
	case "windows":
		run("schtasks", "/End", "/TN", winTask)
	}
}

// Remove stops the bot and removes the autostart entry.
func Remove() error {
	Stop()
	switch runtime.GOOS {
	case "linux":
		run("systemctl", "disable", Name)
		if err := os.Remove(unitPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		run("systemctl", "daemon-reload")
		run("userdel", linuxUser)
	case "darwin":
		if err := os.Remove(plistPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
	case "windows":
		run("schtasks", "/Delete", "/F", "/TN", winTask)
	}
	return nil
}

// Installed says whether the autostart entry exists.
func Installed() bool {
	switch runtime.GOOS {
	case "linux":
		_, err := os.Stat(unitPath)
		return err == nil
	case "darwin":
		_, err := os.Stat(plistPath())
		return err == nil
	case "windows":
		_, err := run("schtasks", "/Query", "/TN", winTask)
		return err == nil
	}
	return false
}

// Running says whether the bot is running now.
func Running() bool {
	switch runtime.GOOS {
	case "linux":
		out, _ := run("systemctl", "is-active", Name)
		return out == "active"
	case "darwin":
		out, err := run("launchctl", "print", "gui/"+uid()+"/"+macLabel)
		return err == nil && strings.Contains(out, "state = running")
	case "windows":
		out, _ := run("schtasks", "/Query", "/TN", winTask, "/FO", "LIST")
		return strings.Contains(out, "Running") || strings.Contains(out, "Выполняется")
	}
	return false
}

// Logs returns the last lines the bot wrote (no secrets: the bot never logs the token).
func Logs(l config.Layout, n int) string {
	switch runtime.GOOS {
	case "windows":
		return tail(filepath.Join(l.State, "butterflynet.log"), n)
	case "linux":
		out, _ := run("journalctl", "-u", Name, "-n", strconv.Itoa(n), "--no-pager", "-o", "cat")
		return out
	case "darwin":
		return tail(macLog(), n)
	}
	return ""
}

func tail(p string, n int) string {
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	if len(data) > 64<<10 {
		data = data[len(data)-64<<10:]
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
