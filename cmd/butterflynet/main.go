// butterflyNET: your own Telegram bot that downloads by link, running on your computer.
//
//	butterflynet                 the installer (menu: install, update, change token, diagnostics, remove)
//	butterflynet --lang en       the installer in English without asking
//	butterflynet run             the bot itself (the system starts it; you do not need to)
//	butterflynet version
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"github.com/Gosha4len/butterflynet/internal/app"
	"github.com/Gosha4len/butterflynet/internal/bot"
	"github.com/Gosha4len/butterflynet/internal/config"
	"github.com/Gosha4len/butterflynet/internal/ui"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "run":
			os.Exit(runBot(args[1:]))
		case "version", "--version", "-v":
			fmt.Println("butterflyNET", app.Version, runtime.GOOS+"/"+runtime.GOARCH, "· GHM · by gosha_4len")
			return
		case "help", "--help", "-h":
			fmt.Println("butterflynet [--lang ru|en] [--no-anim]   installer\nbutterflynet run                          the bot (started by the system)\nbutterflynet version")
			return
		}
	}
	o := ui.Options{Lang: systemLang(), AskLang: true}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--lang":
			if i+1 < len(args) {
				o.Lang, o.AskLang = args[i+1], false
				i++
			}
		case "--no-anim":
			o.NoAnim = true
		}
	}
	if o.Lang != "en" {
		o.Lang = "ru"
	}
	p := tea.NewProgram(ui.New(o))
	m, err := p.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if mm, ok := m.(ui.Model); ok && mm.Failed() {
		os.Exit(1)
	}
}

func systemLang() string {
	for _, k := range []string{"BUTTERFLYNET_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			if strings.HasPrefix(strings.ToLower(v), "ru") {
				return "ru"
			}
			return "en"
		}
	}
	return "ru"
}

func runBot(args []string) int {
	l, err := config.Detect()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for i := 0; i < len(args); i++ {
		if args[i] == "--home" && i+1 < len(args) {
			l = config.Home(args[i+1])
			i++
		}
	}
	l = config.FromEnv(l)
	if runtime.GOOS == "windows" { // the task has no console: write the log to a file
		p := filepath.Join(l.State, "butterflynet.log")
		if st, err := os.Stat(p); err == nil && st.Size() > 5<<20 {
			os.Rename(p, p+".1")
		}
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			log.SetOutput(f)
			defer f.Close()
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	bot.Version = app.Version
	if err := bot.Run(ctx, l); err != nil {
		log.Print(err)
		return 1
	}
	return 0
}
