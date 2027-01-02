// Package ui is the installer screen in the terminal: start animation, language, menu,
// making the bot in @BotFather step by step, finding the owner by /start, progress and result.
package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/Gosha4len/butterflynet/internal/app"
	"github.com/Gosha4len/butterflynet/internal/bot"
	"github.com/Gosha4len/butterflynet/internal/config"
	"github.com/Gosha4len/butterflynet/internal/service"
	"github.com/Gosha4len/butterflynet/internal/setup"
	"github.com/Gosha4len/butterflynet/internal/whole"
)

type screen int

const (
	scIntro screen = iota
	scLang
	scMenu
	scChecking
	scToken
	scOwner
	scAccess
	scPeople
	scKeep
	scKeepOwn
	scConfirm
	scRunning
	scResult
	scDoctor
	scRemove
	scKey
)

type Options struct {
	Lang    string // ru | en, from the system or --lang
	AskLang bool
	NoAnim  bool
}

type item struct {
	id     string
	ru, en string
	dru    string
	den    string
}

var menuItems = []item{
	{"install", "Установить", "Install", "создать бота и поставить всё нужное", "make the bot and install everything"},
	{"update", "Обновить", "Update", "свежие yt-dlp, deno, ffmpeg и эта программа, настройки остаются", "fresh yt-dlp, deno, ffmpeg and this program, settings stay"},
	{"restart", "Перезапустить бота", "Restart the bot", "если бот завис или не отвечает, ничего не меняя", "if the bot hangs or does not answer, changing nothing"},
	{"token", "Сменить токен", "Change the token", "если токен попал не туда или бот новый", "if the token leaked or the bot is new"},
	{"bigfiles", "Большие файлы", "Big files", "присылать до 2000 МБ одним файлом, а не частями", "send up to 2000 MB as one file, not in parts"},
	{"doctor", "Диагностика", "Diagnostics", "посмотреть, что не так, ничего не меняя", "see what is wrong, changing nothing"},
	{"remove", "Удалить", "Remove", "убрать butterflyNET с этого компьютера", "take butterflyNET off this computer"},
}

type Model struct {
	opt     Options
	lang    string
	layout  config.Layout
	scr     screen
	w, h    int
	colors  colorprofile.Profile // what the terminal can show; the intro asks
	frame   int
	started time.Time // when the intro began
	shot    screenful // what of it is on the screen
	cur     int
	mode    string

	installed bool
	instVer   string // version of the installed program, "" if unknown
	restarted bool   // the last update (re)started the bot
	checkErr  string

	input    []rune
	inputErr string
	checking bool
	token    string
	keyID    string // app_id, пока ждём api_hash
	appKey   config.AppKey
	bot      *setup.BotInfo
	owner    *setup.Person
	cancel   context.CancelFunc
	access   string
	people   []config.Person
	keep     int // hours to keep big files

	steps  []app.Step
	events chan tea.Msg
	err    error

	doc     []app.Check
	docLogs string
	quit    bool
}

type tickMsg struct{}
type checkedMsg struct{ err error }
type tokenMsg struct {
	bot *setup.BotInfo
	err error
}
type keyMsg struct {
	key config.AppKey
	err error
}
type ownerMsg struct {
	p   *setup.Person
	err error
}
type eventMsg app.Event
type doneMsg struct{ err error }
type restartedMsg bool
type doctorMsg struct {
	checks []app.Check
	logs   string
}

func New(o Options) Model {
	l, _ := config.Detect()
	m := Model{opt: o, lang: o.Lang, layout: l, scr: scIntro, w: 80, h: 24}
	m.installed = app.Installed(l)
	if m.installed {
		m.instVer = app.InstalledVersion(l)
	}
	if o.NoAnim {
		m.leaveIntro()
	}
	return m
}

// menuCur: where the menu cursor starts. butterflyNET already here → on Update.
func (m Model) menuCur() int {
	if m.installed {
		return 1
	}
	return 0
}

// newVersion: this installer is newer than the installed program (the command always fetches the latest).
func (m Model) newVersion() bool {
	return m.instVer != "" && bot.Newer(app.Version, m.instVer)
}

// leaveIntro opens what comes after the intro, with the cursor where Enter is right.
func (m *Model) leaveIntro() {
	m.scr, m.cur = m.afterIntro(), m.menuCur()
	if m.scr == scLang {
		m.cur = 0
		if m.lang == "en" {
			m.cur = 1
		}
	}
}

func (m Model) afterIntro() screen {
	if m.opt.AskLang {
		return scLang
	}
	return scMenu
}

func (m Model) tick() tea.Cmd {
	if m.scr == scIntro {
		return m.introTick()
	}
	return tea.Tick(55*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func listen(ch chan tea.Msg) tea.Cmd { return func() tea.Msg { return <-ch } }

func (m Model) Init() tea.Cmd { return m.tick() }

func (m Model) s(ru, en string) string {
	if m.lang == "en" {
		return en
	}
	return ru
}

// ---------- updates ----------

// Update рисует экран заново целиком, когда меняется экран или состояние шага (идёт → готово).
// Иначе в некоторых терминалах (символы ✓ и ⠿ там считаются иной ширины) по краям
// оставались куски старых кадров. Ход процентов по-прежнему рисуется частями, без мигания.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	oldScr := m.scr
	oldStates := stepStates(m.steps)
	nm, cmd := m.update(msg)
	if mm, ok := nm.(Model); ok && (mm.scr != oldScr || stepStates(mm.steps) != oldStates) {
		return nm, tea.Batch(cmd, tea.ClearScreen)
	}
	return nm, cmd
}

func stepStates(steps []app.Step) string {
	b := make([]byte, len(steps))
	for i, s := range steps {
		b[i] = byte('0' + s.State)
	}
	return string(b)
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.introMsg(msg)
	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		m.colors = msg.Profile
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		if m.scr == scIntro {
			if m.introNext(); m.frame < introFrames {
				paint := m.introPaint()
				return m, tea.Batch(paint, m.tick())
			}
			m.leaveIntro()
			return m, m.tick()
		}
		m.frame++
		return m, m.tick()
	case checkedMsg:
		if msg.err != nil {
			m.checkErr = msg.err.Error()
			return m, nil
		}
		return m.afterChecks()
	case tokenMsg:
		m.checking = false
		if msg.err != nil {
			if msg.err.Error() == "bad token" {
				m.inputErr = m.s("Telegram не знает такой токен. Скопируй его из @BotFather целиком.", "Telegram does not know this token. Copy all of it from @BotFather.")
			} else {
				m.inputErr = msg.err.Error()
			}
			return m, nil
		}
		m.token, m.bot, m.input, m.inputErr = string(m.input), msg.bot, nil, ""
		if m.mode == "token" {
			return m.startRun()
		}
		return m.waitOwner()
	case keyMsg:
		m.checking = false
		if msg.err != nil {
			m.keyID, m.input = "", nil
			switch {
			case errors.Is(msg.err, whole.ErrKey):
				m.inputErr = m.s("Telegram не знает такой ключ. Скопируй оба значения ещё раз, начни с api_id.", "Telegram does not know this key. Copy both values again, start with api_id.")
			case errors.Is(msg.err, whole.ErrConnect):
				m.inputErr = m.s("Не вышло соединиться с Telegram. Попробуй ещё раз: начни с api_id.", "Could not connect to Telegram. Try again: start with api_id.")
			default:
				m.inputErr = msg.err.Error()
			}
			return m, nil
		}
		m.appKey, m.keyID, m.input, m.inputErr = msg.key, "", nil, ""
		return m.startRun()
	case ownerMsg:
		if msg.err != nil {
			if msg.err != context.Canceled {
				m.inputErr = msg.err.Error()
			}
			return m, nil
		}
		m.owner = msg.p
		return m, nil
	case eventMsg:
		if msg.Index < len(m.steps) {
			m.steps[msg.Index] = msg.Step
		}
		return m, listen(m.events)
	case restartedMsg:
		m.restarted = bool(msg)
		return m, listen(m.events)
	case doneMsg:
		m.err = msg.err
		m.scr = scResult
		m.installed = app.Installed(m.layout)
		m.instVer = ""
		if m.installed {
			m.instVer = app.InstalledVersion(m.layout)
		}
		return m, nil
	case doctorMsg:
		m.doc, m.docLogs = msg.checks, msg.logs
		return m, nil
	case tea.PasteMsg:
		if m.scr == scPeople {
			m.input = append(m.input, []rune(strings.TrimSpace(msg.Content))...)
			m.inputErr = ""
		} else if (m.scr == scToken || m.scr == scKey) && !m.checking {
			m.input = append(m.input, []rune(strings.TrimSpace(msg.Content))...)
			m.inputErr = ""
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m Model) key(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := k.String()
	if key == "ctrl+c" {
		if m.cancel != nil {
			m.cancel()
		}
		if m.scr == scRunning {
			return m, nil // never leave half way
		}
		m.quit = true
		return m, tea.Quit
	}
	switch m.scr {
	case scIntro:
		m.leaveIntro()
	case scLang:
		switch key {
		case "up", "down", "k", "j", "tab":
			m.cur = 1 - m.cur
		case "1":
			m.lang, m.scr, m.cur = "ru", scMenu, m.menuCur()
		case "2":
			m.lang, m.scr, m.cur = "en", scMenu, m.menuCur()
		case "enter":
			m.lang = []string{"ru", "en"}[m.cur]
			m.scr, m.cur = scMenu, m.menuCur()
		case "q", "esc":
			m.quit = true
			return m, tea.Quit
		}
	case scMenu:
		switch key {
		case "up", "k":
			m.cur = (m.cur + len(menuItems) - 1) % len(menuItems)
		case "down", "j":
			m.cur = (m.cur + 1) % len(menuItems)
		case "enter":
			return m.choose(menuItems[m.cur].id)
		case "q", "esc":
			m.quit = true
			return m, tea.Quit
		default:
			if len(key) == 1 && key[0] >= '1' && int(key[0]-'1') < len(menuItems) {
				return m.choose(menuItems[key[0]-'1'].id)
			}
		}
	case scChecking:
		if key == "esc" || key == "q" || key == "enter" {
			m.scr, m.checkErr = scMenu, ""
		}
	case scToken:
		if m.checking {
			return m, nil
		}
		switch key {
		case "esc":
			m.scr, m.input, m.inputErr = scMenu, nil, ""
		case "enter":
			t := strings.TrimSpace(string(m.input))
			if !config.LooksLikeToken(t) {
				m.inputErr = m.s("Это не похоже на токен. Он выглядит так: 123456789:AAH…, около 46 знаков.", "This does not look like a token. It looks like 123456789:AAH…, about 46 characters.")
				return m, nil
			}
			m.input, m.checking, m.inputErr = []rune(t), true, ""
			return m, func() tea.Msg {
				b, err := setup.CheckToken(context.Background(), t)
				return tokenMsg{b, err}
			}
		case "backspace":
			if len(m.input) > 0 {
				m.input = m.input[:len(m.input)-1]
			}
		case "ctrl+u":
			m.input = nil
		default:
			if t := k.Text; t != "" {
				for _, r := range t {
					if unicode.IsPrint(r) && !unicode.IsSpace(r) {
						m.input = append(m.input, r)
					}
				}
				m.inputErr = ""
			}
		}
	case scKey:
		if m.checking {
			return m, nil
		}
		switch key {
		case "esc":
			if m.keyID != "" {
				m.keyID, m.input, m.inputErr = "", []rune(m.keyID), ""
			} else {
				m.scr, m.input, m.inputErr = scMenu, nil, ""
			}
		case "enter":
			v := strings.TrimSpace(string(m.input))
			if m.keyID == "" {
				if _, ok := config.ParseAppKey(v, strings.Repeat("0", 32)); !ok {
					m.inputErr = m.s("api_id это только цифры, например 1234567.", "api_id is digits only, like 1234567.")
					return m, nil
				}
				m.keyID, m.input, m.inputErr = v, nil, ""
				return m, nil
			}
			k, ok := config.ParseAppKey(m.keyID, v)
			if !ok {
				m.inputErr = m.s("api_hash это 32 знака: цифры и буквы от a до f.", "api_hash is 32 characters: digits and letters a to f.")
				return m, nil
			}
			m.checking, m.inputErr = true, ""
			l := m.layout
			return m, func() tea.Msg {
				token, err := config.ReadToken(l.TokenFile())
				if err == nil {
					err = whole.Check(context.Background(), k, token)
				}
				return keyMsg{k, err}
			}
		case "backspace":
			if len(m.input) > 0 {
				m.input = m.input[:len(m.input)-1]
			}
		case "ctrl+u":
			m.input = nil
		default:
			for _, r := range k.Text {
				if unicode.IsPrint(r) && !unicode.IsSpace(r) {
					m.input = append(m.input, r)
					m.inputErr = ""
				}
			}
		}
	case scOwner:
		switch {
		case key == "esc":
			if m.cancel != nil {
				m.cancel()
			}
			m.scr, m.owner = scToken, nil
		case m.owner != nil && (key == "enter" || key == "y"):
			setup.Say(context.Background(), m.token, m.owner.Chat, m.s(
				"👋 Нашёл тебя. Заканчиваю установку на компьютере, через минуту можно кидать ссылки.",
				"👋 Found you. Finishing the install on the computer, in a minute you can send links."))
			m.scr, m.cur = scAccess, 0
		case m.owner != nil && key == "n":
			m.owner = nil
			return m.waitOwner()
		}
	case scAccess:
		modes := []string{config.AccessOwner, config.AccessList, config.AccessAll}
		switch key {
		case "up", "k":
			m.cur = (m.cur + 2) % 3
		case "down", "j", "tab":
			m.cur = (m.cur + 1) % 3
		case "1", "2", "3":
			m.cur = int(key[0] - '1')
			fallthrough
		case "enter":
			m.access = modes[m.cur]
			if m.access == config.AccessList {
				m.scr, m.input, m.inputErr = scPeople, nil, ""
			} else {
				m.scr, m.cur = scKeep, 0
			}
		case "esc":
			m.scr = scOwner
		}
	case scPeople:
		switch key {
		case "esc":
			m.scr, m.input, m.inputErr = scAccess, nil, ""
		case "enter":
			line := strings.TrimSpace(string(m.input))
			if line == "" {
				m.scr, m.cur, m.inputErr = scKeep, 0, ""
				return m, nil
			}
			p, ok := config.ParsePerson(line)
			switch {
			case !ok:
				m.inputErr = m.s("Сначала ID (только цифры), потом подпись: 123456789 Мама", "The ID first (digits only), then a note: 123456789 Mom")
			case p.Note == "":
				m.inputErr = m.s("Добавь подпись после ID, чтобы потом знать, кто это: 123456789 Мама", "Add a note after the ID so you know later who it is: 123456789 Mom")
			case m.owner != nil && p.ID == m.owner.ID:
				m.inputErr = m.s("Это ты, тебя добавлять не нужно 🙂", "That is you, no need to add yourself 🙂")
			default:
				dup := false
				for i := range m.people {
					if m.people[i].ID == p.ID {
						m.people[i].Note, dup = p.Note, true
					}
				}
				if !dup {
					m.people = append(m.people, p)
				}
				m.input, m.inputErr = nil, ""
			}
		case "backspace":
			if len(m.input) > 0 {
				m.input = m.input[:len(m.input)-1]
			} else if len(m.people) > 0 {
				m.people = m.people[:len(m.people)-1]
			}
		case "space":
			m.input = append(m.input, ' ')
		default:
			if t := k.Text; t != "" {
				for _, r := range t {
					if unicode.IsPrint(r) {
						m.input = append(m.input, r)
					}
				}
				m.inputErr = ""
			}
		}
	case scKeep:
		n := len(config.KeepChoices) + 2 // ещё «свой срок» и «не хранить»
		switch key {
		case "up", "k":
			m.cur = (m.cur + n - 1) % n
		case "down", "j", "tab":
			m.cur = (m.cur + 1) % n
		case "1", "2", "3", "4", "5", "6":
			m.cur = int(key[0] - '1')
			fallthrough
		case "enter":
			switch {
			case m.cur < len(config.KeepChoices):
				m.keep, m.scr = config.KeepChoices[m.cur], scConfirm
			case m.cur == n-2:
				m.scr, m.input, m.inputErr = scKeepOwn, nil, ""
			default:
				m.keep, m.scr = 0, scConfirm
			}
		case "esc":
			m.scr, m.cur = scAccess, 0
		}
	case scKeepOwn:
		switch key {
		case "esc":
			m.scr, m.input, m.inputErr = scKeep, nil, ""
		case "enter":
			h, ok := config.ParseKeep(string(m.input))
			if !ok {
				m.inputErr = m.s("Напиши, например: 6 часов, 3 дня, 2 недели. Самое большее 30 дней.", "Write it like: 6 hours, 3 days, 2 weeks. At most 30 days.")
				return m, nil
			}
			m.keep, m.scr, m.input, m.inputErr = h, scConfirm, nil, ""
		case "backspace":
			if len(m.input) > 0 {
				m.input = m.input[:len(m.input)-1]
			}
		case "space":
			m.input = append(m.input, ' ')
		default:
			for _, r := range k.Text {
				if unicode.IsPrint(r) && len(m.input) < 30 {
					m.input = append(m.input, r)
				}
			}
			m.inputErr = ""
		}
	case scConfirm:
		switch key {
		case "enter", "y":
			return m.startRun()
		case "esc", "n", "q":
			m.scr = scMenu
		}
	case scRemove:
		switch key {
		case "y":
			return m.startRun()
		case "n", "esc", "q", "enter":
			m.scr = scMenu
		}
	case scResult, scDoctor:
		switch key {
		case "q", "esc":
			m.quit = true
			return m, tea.Quit
		case "enter", "m":
			m.scr, m.cur, m.err = scMenu, m.menuCur(), nil
		}
	}
	return m, nil
}

func (m Model) choose(id string) (tea.Model, tea.Cmd) {
	m.mode, m.checkErr, m.err = id, "", nil
	switch id {
	case "doctor":
		m.scr, m.doc, m.docLogs = scDoctor, nil, ""
		l := m.layout
		return m, func() tea.Msg {
			c, logs := app.Doctor(context.Background(), l)
			return doctorMsg{c, logs}
		}
	case "remove":
		if err := service.Supported(); err != nil {
			m.scr, m.checkErr = scChecking, err.Error()
			return m, nil
		}
		m.scr = scRemove
		return m, nil
	}
	m.scr = scChecking
	return m, func() tea.Msg {
		if err := service.Supported(); err != nil {
			return checkedMsg{err}
		}
		if id == "install" && app.Installed(m.layout) {
			service.Stop() // the running bot would take the /start meant for the installer
		}
		if (id == "update" || id == "token" || id == "restart" || id == "bigfiles") && !app.Installed(m.layout) {
			return checkedMsg{fmt.Errorf("%s", m.s("butterflyNET здесь ещё не установлен, выбери «Установить».", "butterflyNET is not installed here yet, choose Install."))}
		}
		return checkedMsg{app.CheckNet(context.Background())}
	}
}

func (m Model) afterChecks() (tea.Model, tea.Cmd) {
	switch m.mode {
	case "update", "restart":
		return m.startRun()
	case "bigfiles":
		m.scr, m.keyID, m.input, m.inputErr = scKey, "", nil, ""
	default: // install, token
		m.scr, m.input, m.inputErr = scToken, nil, ""
	}
	return m, nil
}

func (m Model) waitOwner() (tea.Model, tea.Cmd) {
	m.scr, m.owner, m.inputErr = scOwner, nil, ""
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	token := m.token
	return m, func() tea.Msg {
		p, err := setup.WaitForStart(ctx, token)
		return ownerMsg{p, err}
	}
}

func (m Model) startRun() (tea.Model, tea.Cmd) {
	m.scr, m.restarted = scRunning, false
	m.events = make(chan tea.Msg, 64)
	ch, l := m.events, m.layout
	emit := func(e app.Event) { ch <- eventMsg(e) }
	var work func() error
	switch m.mode {
	case "install":
		m.steps = app.InstallSteps(false)
		plan := &app.Plan{Lang: m.lang, Token: m.token, Bot: m.bot, Owner: m.owner, Access: m.access, People: m.people, Keep: m.keep}
		work = func() error {
			_, err := app.Install(context.Background(), l, plan, emit)
			return err
		}
	case "update":
		m.steps = app.InstallSteps(true)
		work = func() error {
			restarted, err := app.Install(context.Background(), l, nil, emit)
			ch <- restartedMsg(restarted)
			return err
		}
	case "restart":
		m.steps = app.RestartSteps()
		work = func() error { return app.Restart(l, emit) }
	case "token":
		m.steps = []app.Step{{ID: "token", RU: "Новый токен и перезапуск бота", EN: "New token and bot restart"}}
		token := m.token
		work = func() error {
			emit(app.Event{Index: 0, Step: app.Step{RU: m.steps[0].RU, EN: m.steps[0].EN, State: app.Running}})
			err := app.ChangeToken(l, token)
			st := app.Done
			if err != nil {
				st = app.Failed
			}
			emit(app.Event{Index: 0, Step: app.Step{RU: m.steps[0].RU, EN: m.steps[0].EN, State: st}})
			return err
		}
	case "bigfiles":
		m.steps = []app.Step{{ID: "key", RU: "Ключ и перезапуск бота", EN: "The key and bot restart"}}
		step, k := m.steps[0], m.appKey
		work = func() error {
			step.State = app.Running
			emit(app.Event{Index: 0, Step: step})
			err := app.SetAppKey(l, k)
			step.State = app.Done
			if err != nil {
				step.State = app.Failed
			}
			emit(app.Event{Index: 0, Step: step})
			return err
		}
	case "remove":
		m.steps = app.RemoveSteps()
		work = func() error { return app.Remove(l, emit) }
	}
	go func() { ch <- doneMsg{work()} }()
	return m, listen(ch)
}

// Contact is printed once the full screen is gone: after an installation, or when something failed.
func (m Model) Contact() string {
	if m.scr != scResult || m.err == nil && m.mode != "install" {
		return ""
	}
	return m.s("Нашёл ошибку, есть идея или вопрос?", "Found a fault, have an idea or a question?") + "\n  " + config.Mail + "\n  " + config.Issues + "\n"
}

// Failed tells main whether to exit with an error code.
func (m Model) Failed() bool { return m.err != nil }

// ---------- look ----------

var (
	cAccent = lipgloss.Color("#5FD3BC")
	cDim    = lipgloss.Color("#6B7280")
	cOK     = lipgloss.Color("#4ADE80")
	cBad    = lipgloss.Color("#F87171")
	cCode   = lipgloss.Color("#2F5E57")
	cLink   = lipgloss.Color("#7DB8FF")

	stTitle = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
	stDim   = lipgloss.NewStyle().Foreground(cDim)
	stSel   = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
	stOK    = lipgloss.NewStyle().Foreground(cOK)
	stBad   = lipgloss.NewStyle().Foreground(cBad).Bold(true)
	stCode  = lipgloss.NewStyle().Foreground(cCode)
	stLink  = lipgloss.NewStyle().Foreground(cLink).Underline(true)
	stBox   = lipgloss.NewStyle().Padding(1, 3)
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m Model) spin() string { return stSel.Render(spinner[m.frame%len(spinner)]) }

// link is clickable in terminals that understand OSC 8; others show the plain address.
func link(url string) string {
	return "\x1b]8;;" + url + "\x1b\\" + stLink.Render(url) + "\x1b]8;;\x1b\\"
}

func (m Model) View() tea.View {
	var body string
	switch m.scr {
	case scIntro:
		// drawn past Bubble Tea, see paint.go
	case scLang:
		body = m.viewLang()
	case scMenu:
		body = m.viewMenu()
	case scChecking:
		body = m.viewChecking()
	case scToken:
		body = m.viewToken()
	case scOwner:
		body = m.viewOwner()
	case scAccess:
		body = m.viewAccess()
	case scPeople:
		body = m.viewPeople()
	case scKeep:
		body = m.viewKeep()
	case scKeepOwn:
		body = m.viewKeepOwn()
	case scConfirm:
		body = m.viewConfirm()
	case scRunning:
		body = m.viewRunning()
	case scResult:
		body = m.viewResult()
	case scDoctor:
		body = m.viewDoctor()
	case scRemove:
		body = m.viewRemove()
	case scKey:
		body = m.viewKey()
	}
	v := tea.NewView(body)
	v.AltScreen = true
	return v
}

func (m Model) header() string {
	return stTitle.Render("butterflyNET") + stDim.Render("  "+app.Version+"  ·  by "+author)
}

// The intro: lines of what a downloader prints run across the screen while the name is typed in the middle.
var codeWords = []string{"[youtube]", "[instagram]", "[soundcloud]", "[pinterest]", "format=137+140", "1080p", "720p", "avc1", "opus", "m4a",
	"320k", "frag", "merge", "ffmpeg", "mp4", "-x", "--audio-quality", "dash", "hls", "itag=251", "id3v2", "cover", "eta", "MiB/s", "[tiktok]", "[yandexmusic]", "[vk]", "[twitch]", "[twitter]"}

// The intro has three parts, like a game shows its makers first:
//  1. the studio: "GHM" opens up into "Gosha Help Me", with "представляет" under it;
//  2. what a downloader prints gathers into the emblem, turns into glass and flies round to us;
//  3. the wings break into pollen, part of it flies to the centre and becomes "butterflyNET".
//
// Every frame is a pure function of the frame number, so the picture is the same on every run.
func (m Model) introScreen() []icell {
	g := m.introGeom()
	var cells []icell
	f := m.frame
	switch {
	case g.uy < 7: // too small for the picture: just the name
		cells = m.nameCells(g, func(int) float64 { return 1 }, -1)
	case f < studioEnd:
		cells = m.studioCells(g, float64(f)/fps)
	case f < wingsEnd:
		cells = m.wingCells(g, f-studioEnd)
	case f < finaleEnd:
		cells = m.finaleCells(g, float64(f-wingsEnd)/fps)
	default:
		h := float64(f-finaleEnd) / fps
		cells = append(m.nameCells(g, func(int) float64 { return 1 }, h), m.tagCells(g, 1)...)
		cells = append(cells, nameSparks(g, h)...)
	}
	hint := m.s("любая клавиша - пропустить", "any key - skip")
	out := g.grid(cells)
	if m.h > 1 {
		for x := range m.w {
			c := icell{ch: ' ', c: rgb{105, 100, 130}, bg: colNight}
			if t := []rune(hint); x < len(t) {
				c.ch = t[x]
			}
			out = append(out, c)
		}
	}
	return out
}

const (
	fps         = 60.0
	studioEnd   = 120             // 2 s
	wingsEnd    = studioEnd + 214 // code, glass, two beats and a turn to us, a wave of colour: 3.6 s
	finaleEnd   = wingsEnd + 144  // 2.4 s
	introFrames = finaleEnd + 72  // the name stays a moment, a light runs over it
	beatOpen    = 1.45            // by then all of it is glass
	beatLen     = 0.75
	productName = "butterflyNET"
	author      = "gosha_4len"
)

var (
	sparkRunes = []rune{'✦', '✧', '⋆', '·', '°'}

	colCore  = rgb{110, 235, 255} // ice cyan: body, centre, "butterfly"
	colMid   = rgb{140, 110, 255} // indigo
	colEdge  = rgb{235, 110, 255} // magenta: the wing edge and "NET"
	colNight = rgb{5, 4, 12}      // the whole intro is on it, so that it looks the same in a light terminal
	colSpark = rgb{190, 160, 255}
	colWhite = rgb{245, 250, 255}
	colGrey  = rgb{150, 145, 175}
)

// icell is one character of the intro at a (possibly fractional) place.
type icell struct {
	x, y float64
	ch   rune
	c    rgb
	bg   rgb // black means the night behind everything
	bold bool
	top  bool // drawn over everything else
}

// lit is the brighter of the two colours of a cell.
func (c icell) lit() rgb {
	if c.bg.sum() > c.c.sum() {
		return c.bg
	}
	return c.c
}

// introGeom: where the emblem is; ux and uy are the columns and rows in half of its width.
type introGeom struct {
	w, h        int // the drawing area: the whole window minus the hint line
	ux, uy, top float64
	cx, row     int // the body column and the row of the name
}

func (m Model) introGeom() introGeom {
	ph := m.h - 2
	uy := float64(ph) / emTall * 0.93                           // raised wings are taller
	ux := math.Min(uy*cellTall, math.Min(float64(m.w)/2-1, 62)) // wider than that is too much for a slow line
	uy = ux / cellTall
	return introGeom{w: m.w, h: max(m.h-1, 1), ux: ux, uy: uy, top: math.Round((float64(m.h-1) - emTall*uy) / 2), cx: m.w / 2, row: max(m.h/2-1, 0)}
}

// grid puts the cells on the screen, row after row; "top" cells win, otherwise the later cell wins.
func (g introGeom) grid(cells []icell) []icell {
	grid := make([]icell, g.w*g.h)
	used := make([]bool, g.w*g.h)
	place := func(c icell) {
		x, y := int(math.Round(c.x)), int(math.Round(c.y))
		if x < 0 || y < 0 || x >= g.w || y >= g.h || used[y*g.w+x] {
			return
		}
		used[y*g.w+x] = true
		grid[y*g.w+x] = c
	}
	for i := len(cells) - 1; i >= 0; i-- {
		if cells[i].top {
			place(cells[i])
		}
	}
	for i := len(cells) - 1; i >= 0; i-- {
		if !cells[i].top {
			place(cells[i])
		}
	}
	for i := range grid {
		c := &grid[i]
		if !used[i] {
			c.ch = ' '
		}
		if c.bg == (rgb{}) {
			c.bg = colNight
		}
		if c.ch >= '▀' && c.ch <= '▟' && c.c.near(c.bg) { // one colour: no character is needed
			c.ch = ' '
		}
	}
	return grid
}

// ---------- 1. the studio ----------

func (m Model) studioCells(g introGeom, u float64) []icell {
	var out []icell
	words := []string{"Gosha", "Help", "Me"}
	full := strings.Join(words, " ")
	x0 := float64(g.cx) - float64(len(full))/2
	row := float64(g.row - 1)
	fade := clamp01(u/0.35) * (1 - clamp01((u-1.65)/0.35))
	slide := easeInOut((u - 0.45) / 0.45)
	pos := 0
	for i, w := range words {
		start := float64(g.cx - 1 + i)
		out = append(out, icell{x: start + (x0+float64(pos)-start)*slide, y: row, ch: rune(w[0]),
			c: mix(colWhite, colCore, slide).dim(fade), bold: true, top: true})
		for j := 1; j < len(w); j++ {
			at := 0.75 + float64(j-1)*0.07 + float64(i)*0.05
			if k := clamp01((u - at) / 0.15); k > 0 {
				out = append(out, icell{x: x0 + float64(pos+j), y: row, ch: rune(w[j]), c: colGrey.dim(k * fade)})
			}
		}
		pos += len(w) + 1
	}
	if k := clamp01((u-1.0)/0.3) * fade; k > 0 {
		pres := []rune(m.s("представляет", "presents"))
		px := float64(g.cx) - float64(len(pres))/2
		for i, ch := range pres {
			out = append(out, icell{x: px + float64(i), y: row + 2, ch: ch, c: rgb{110, 105, 135}.dim(k)})
		}
	}
	return out
}

// ---------- 2. the wings ----------

// wingPose is the butterfly t seconds after the studio: it flies in, turned
// away and to the side, beats its wings twice, and comes to rest as the emblem.
func wingPose(t float64) pose {
	rest := easeInOut((t - 1.05) / 1.45) // 1 when it has turned to us
	p := pose{beat: 2*math.Pi*(t-0.6)/0.92 + math.Pi/2, force: 1 - easeInOut((t-1.5)/0.95), t: t,
		tilt: 0.98 * (1 - rest), heading: -0.55 * (1 - rest), x: 0.1 * (1 - rest), size: 1 - 0.1*(1-rest)}
	p.y = p.force * (0.06 + 0.06*math.Sin(p.beat-0.3)) // the body sinks while the wings go up
	p.grown, p.code = easeInOut((t-0.45)/0.95), (t-0)*3.4
	p.light = 2 * (t - 2.55)
	return p
}

func (m Model) wingCells(g introGeom, f int) []icell {
	t := float64(f) / fps
	return append(introPollen(g, f, m.sparks()), g.butterfly(wingPose(t), f, m.blocks())...)
}

// introPollen: specks that leave the wings, up to thirty a second, and fade out in 0.7 s.
func introPollen(g introGeom, f int, sparks []rune) []icell {
	var out []icell
	for s := max(0, f/2-22); s <= f/2; s++ {
		r := rand.New(rand.NewPCG(uint64(s), 7))
		if r.Float64() > 0.65 {
			continue
		}
		side := 1.0
		if r.IntN(2) == 0 {
			side = -1
		}
		sx, sy := g.ux/37.8, g.uy/15.3 // the first sketch was drawn on a 90 x 34 screen
		x0 := float64(g.cx) + side*0.85*(8+r.Float64()*26)*sx
		y0 := g.top + emMiddle*g.uy + (r.Float64()-0.3)*16*sy
		vx, vy := side*(0.15+r.Float64()*0.3)*sx, (0.1+r.Float64()*0.25)*sy
		a := float64(f)/2 - float64(s)
		if life := 1 - a*0.045; life > 0 {
			out = append(out, icell{x: x0 + vx*a, y: y0 + vy*a, ch: sparks[(s*7)%len(sparks)], c: colSpark.dim(life)})
		}
	}
	return out
}

// ---------- 3. pollen becomes the name ----------

func (m Model) finaleCells(g introGeom, u float64) []icell {
	const fly, travel = 0.55, 1.0
	t := float64(wingsEnd-studioEnd) / fps
	snap := g.butterfly(wingPose(t), wingsEnd-studioEnd, m.blocks())
	snap = slices.DeleteFunc(snap, func(c icell) bool { return c.lit().sum() < 90 }) // the glow around the wings just goes out
	sparks := m.sparks()
	names := m.nameCells(g, func(int) float64 { return 1 }, -1)
	r := rand.New(rand.NewPCG(42, 1))
	order := r.Perm(len(snap))
	target := map[int]int{} // index in snap -> index in names
	for j := range names {
		for k := 0; k < 4 && j*4+k < len(order); k++ {
			target[order[j*4+k]] = j
		}
	}
	arrive := map[int]float64{}
	var out []icell
	for i, c := range snap {
		dx, dy := (c.x-float64(g.cx))/2.4, c.y-float64(g.row)
		l := math.Max(math.Hypot(dx, dy), 1e-6)
		dist := 2 + r.Float64()*7
		sx, sy := c.x+dx/l*dist*2.4, c.y+dy/l*dist*0.9+1.5
		delay := r.Float64() * 0.3
		if j, ok := target[i]; ok {
			at := delay + fly + travel
			if old, seen := arrive[j]; !seen || at < old {
				arrive[j] = at
			}
		}
		a := easeOut((u - delay) / fly)
		x, y := c.x+(sx-c.x)*a, c.y+(sy-c.y)*a
		if a <= 0 { // not its turn yet: still glass
			out = append(out, c)
			continue
		}
		col := mix(c.lit(), colSpark, a*0.35)
		ch := c.ch
		if a >= 0.25 {
			ch = sparks[(int(c.x)*7+int(c.y)*11)%len(sparks)]
		}
		alpha := 1.0
		if j, ok := target[i]; ok {
			b := (u - delay - fly) / travel
			if b >= 1 {
				continue
			}
			if b > 0 {
				e := easeInOut(b)
				x, y = sx+(names[j].x-sx)*e, sy+(names[j].y-sy)*e
				col = mix(colSpark, colWhite, e)
			}
		} else {
			alpha = 1 - clamp01((u-0.25)/0.8)
		}
		if alpha > 0 {
			out = append(out, icell{x: x, y: y, ch: ch, c: col.dim(alpha)})
		}
	}
	out = append(out, m.nameCells(g, func(j int) float64 { return (u - arrive[j]) / 0.35 }, -1)...)
	if k := (u - (float64(finaleEnd-wingsEnd)/fps - 0.5)) / 0.5; k > 0 {
		out = append(out, m.tagCells(g, k)...)
	}
	return out
}

// nameCells: "butterfly" in ice cyan, the rest in magenta. reveal(j) goes 0..1 for letter j: a
// white flash that settles into the colour. glow >= 0 is the seconds since the name is whole: a
// light opens from its middle to both ends, and behind it the letters play like the wings did.
func (m Model) nameCells(g introGeom, reveal func(int) float64, glow float64) []icell {
	name := []rune(productName)
	net := strings.Index(productName, "NET")
	x0 := g.cx - len(name)/2
	var out []icell
	for j, ch := range name {
		k := reveal(j)
		if k <= 0 {
			continue
		}
		base := colCore
		if j >= net {
			base = colEdge
		}
		col := base
		switch {
		case k < 0.6:
			col = colWhite.dim(k / 0.6)
		case k < 1:
			col = mix(colWhite, base, (k-0.6)/0.4)
		}
		x := float64(x0 + j)
		if glow >= 0 {
			from := math.Abs(x - float64(g.cx) + 0.5)
			reach := 11 * easeOut(glow/0.7)
			if from < reach {
				film := 2 * math.Pi * (from*0.09 - glow*0.9)
				play := rgb{150 + 100*math.Cos(film), 165 + 85*math.Cos(film-2.1), 225 + 30*math.Cos(film-4.2)}
				col = mix(col, play, 0.75*(1-easeInOut((glow-0.45)/0.65)))
			}
			col = mix(col, colWhite, 0.95*math.Exp(-(from-reach)*(from-reach)/3)*(1-clamp01((glow-0.5)/0.3)))
		}
		out = append(out, icell{x: x, y: float64(g.row), ch: ch, c: col, bold: true, top: true})
	}
	return out
}

// nameSparks: when the light leaves the name, a little pollen flies off it and goes out.
func nameSparks(g introGeom, h float64) []icell {
	r := rand.New(rand.NewPCG(3, 9))
	var out []icell
	for i := range 22 {
		x := (r.Float64()*2 - 1) * float64(len(productName)) / 2
		up, far, late := 1-2*float64(i%2), 0.6+r.Float64()*1.9, math.Abs(x)*0.045+r.Float64()*0.08
		k := (h - late) / (0.45 + r.Float64()*0.25)
		if k <= 0 || k >= 1 {
			continue
		}
		e := easeOut(k)
		out = append(out, icell{x: float64(g.cx) + x*(1+0.9*e), y: float64(g.row) - up*(0.5+far*e), ch: sparkRunes[i%len(sparkRunes)],
			c: mix(colWhite, mix(colCore, colEdge, r.Float64()), k).dim(1 - k*k)})
	}
	return out
}

func (m Model) tagCells(g introGeom, k float64) []icell {
	tag := []rune(m.s("кидаешь ссылку, получаешь файл", "send a link, get the file"))
	x0 := float64(g.cx) - float64(len(tag))/2
	out := make([]icell, 0, len(tag)+16)
	for i, ch := range tag {
		if ch != ' ' {
			out = append(out, icell{x: x0 + float64(i), y: float64(g.row + 2), ch: ch, c: colSpark.dim(easeOut(k)), top: true})
		}
	}
	by := []rune("by " + author) // the author, quietly under the tagline
	bx := float64(g.cx) - float64(len(by))/2
	for i, ch := range by {
		if ch != ' ' {
			out = append(out, icell{x: bx + float64(i), y: float64(g.row + 4), ch: ch, c: rgb{110, 105, 135}.dim(easeOut(k)), top: true})
		}
	}
	return out
}

// ---------- helpers ----------

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }
func easeOut(v float64) float64 { return 1 - math.Pow(1-clamp01(v), 3) }
func easeInOut(v float64) float64 {
	v = clamp01(v)
	if v < 0.5 {
		return 4 * v * v * v
	}
	return 1 - math.Pow(-2*v+2, 3)/2
}

type rgb struct{ r, g, b float64 }

func mix(a, c rgb, k float64) rgb {
	k = clamp01(k)
	return rgb{a.r + (c.r-a.r)*k, a.g + (c.g-a.g)*k, a.b + (c.b-a.b)*k}
}

func (c rgb) sum() float64      { return c.r + c.g + c.b }
func (c rgb) dim(k float64) rgb { return rgb{c.r * k, c.g * k, c.b * k} }

// introCode is one row of downloader output; rows scroll left and right in turn.
func introCode(y, f int) []rune {
	r := rand.New(rand.NewPCG(uint64(y), 11))
	var s strings.Builder
	for s.Len() < 400 {
		fmt.Fprintf(&s, "%s·%d%%·", codeWords[r.IntN(len(codeWords))], r.IntN(100))
	}
	src := []rune(s.String())
	shift := (f / 4) % len(src)
	if y%2 == 0 {
		shift = len(src) - shift
	}
	return append(src[shift:], src[:shift]...)
}

func cellPhase(x, y int) float64 {
	h := uint32(x)*73856093 ^ uint32(y)*19349663
	return float64(h%628) / 100
}

func (m Model) item(sel bool, text, detail string) string {
	if sel {
		return fmt.Sprintf(" %s %s  %s\n", stSel.Render("›"), stSel.Render(text), stDim.Render(detail))
	}
	return fmt.Sprintf("   %s\n", text)
}

// viewLang speaks both languages: the person may not read the one the system picked.
func (m Model) viewLang() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString("Выбери язык установки и бота.\n")
	b.WriteString(stDim.Render("Choose the language of the installer and the bot.") + "\n\n")
	for i, n := range []string{"Русский", "English"} {
		b.WriteString(m.item(i == m.cur, fmt.Sprintf("%d  %s", i+1, n), ""))
	}
	b.WriteString("\n" + stDim.Render("↑/↓ · Enter - дальше / continue · q - выход / quit"))
	return stBox.Render(b.String())
}

func (m Model) viewMenu() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	if m.installed {
		b.WriteString(m.s("butterflyNET уже стоит на этом компьютере", "butterflyNET is already on this computer"))
		if m.instVer != "" {
			b.WriteString(" (" + m.instVer + ")")
		}
		b.WriteString(".\n")
		switch {
		case m.newVersion():
			b.WriteString(stOK.Render(fmt.Sprintf(m.s("Вышла новая версия %s: жми Enter, чтобы обновить.\nТокен, люди и настройки останутся.",
				"Version %s is out: press Enter to update.\nThe token, people and settings stay."), app.Version)) + "\n")
		case m.instVer != "" && m.instVer == app.Version:
			b.WriteString(stDim.Render(m.s("Это последняя версия. «Обновить» освежит yt-dlp, deno и ffmpeg.",
				"This is the latest version. Update refreshes yt-dlp, deno and ffmpeg.")) + "\n")
		}
		b.WriteString("\n")
	} else {
		b.WriteString(m.s("Свой Telegram-бот, который качает по ссылке:\nYouTube, Instagram, TikTok, VK Видео, Twitch, X,\nPinterest, SoundCloud, Spotify, Яндекс Музыка\nи ещё больше тысячи сайтов через yt-dlp.\nРаботает на этом компьютере, а кто им пользуется, решаешь ты.",
			"Your own Telegram bot that downloads by link:\nYouTube, Instagram, TikTok, VK Video, Twitch, X,\nPinterest, SoundCloud, Spotify, Yandex Music\nand over a thousand more sites through yt-dlp.\nIt runs on this computer, and you decide who may use it.") + "\n\n")
	}
	for i, it := range menuItems {
		b.WriteString(m.item(i == m.cur, fmt.Sprintf("%d  %s", i+1, m.s(it.ru, it.en)), m.s(it.dru, it.den)))
	}
	b.WriteString("\n" + stDim.Render(m.s("↑/↓ · Enter - выбрать · q - выход", "↑/↓ · Enter - choose · q - quit")))
	b.WriteString("\n" + stDim.Render(m.s("Только для личного использования и тестирования : )", "For personal use and testing only : )")))
	return stBox.Render(b.String())
}

func (m Model) viewChecking() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	if m.checkErr == "" {
		b.WriteString(m.spin() + " " + m.s("Проверяю систему и связь…", "Checking the system and the connection…"))
		return stBox.Render(b.String())
	}
	b.WriteString(stBad.Render("✗ ") + translateErr(m.lang, m.checkErr) + "\n\n")
	b.WriteString(stDim.Render(m.s("Enter - назад в меню", "Enter - back to the menu")))
	return stBox.Render(b.String())
}

func translateErr(lang, s string) string {
	if lang == "en" {
		return s
	}
	ru := map[string]string{
		"run it with sudo":                          "Запусти с sudo: установка ставит службу для всей системы.",
		"this Linux has no systemd":                 "В этом Linux нет systemd, автозапуск поставить некуда.",
		"on macOS run it without sudo, as yourself": "На macOS запускай без sudo, от своего имени.",
		"open PowerShell as administrator":          "Открой PowerShell от имени администратора.",
	}
	if r, ok := ru[s]; ok {
		return r
	}
	if strings.HasPrefix(s, "no connection to ") {
		return "Нет связи с " + strings.TrimPrefix(s, "no connection to ") + ". Проверь интернет."
	}
	return s
}

func (m Model) viewToken() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	if m.mode == "token" {
		b.WriteString(stTitle.Render(m.s("Новый токен", "New token")) + "\n\n")
		b.WriteString(m.s("В @BotFather: /mybots → твой бот → API Token → Revoke current token.\nСкопируй новый и вставь сюда.",
			"In @BotFather: /mybots → your bot → API Token → Revoke current token.\nCopy the new one and paste it here.") + "\n")
		b.WriteString("  " + link(setup.BotFather) + "\n\n")
	} else {
		b.WriteString(stTitle.Render(m.s("Шаг 1 из 2 · создаём бота", "Step 1 of 2 · making the bot")) + "\n\n")
		b.WriteString(m.s("Ботов в Telegram делает официальный бот @BotFather. Это минута:", "Telegram bots are made by the official @BotFather bot. It takes a minute:") + "\n\n")
		steps := []string{
			m.s("Открой @BotFather в Telegram и нажми «Старт»:", "Open @BotFather in Telegram and tap Start:") + "\n     " + link(setup.BotFather),
			m.s("Отправь ему /newbot (или нажми Open → Create a new bot).", "Send it /newbot (or tap Open → Create a new bot)."),
			m.s("Имя: любое, например «Моя качалка». Потом его можно поменять в самом боте.", "Name: anything, like \"My downloader\". You can change it later in the bot itself."),
			m.s("Адрес: латиницей, в конце обязательно bot, например vasya_kachalka_bot.", "Address: Latin letters, must end in bot, like jane_downloader_bot."),
			m.s("BotFather ответит сообщением с токеном: строка вида 123456789:AAH… Скопируй её.", "BotFather replies with a token: a line like 123456789:AAH… Copy it."),
		}
		for i, s := range steps {
			fmt.Fprintf(&b, "  %s %s\n", stSel.Render(fmt.Sprintf("%d.", i+1)), s)
		}
		b.WriteString("\n")
	}
	b.WriteString(m.s("Вставь токен:", "Paste the token:") + "\n")
	b.WriteString("  " + stSel.Render("› ") + maskToken(string(m.input)))
	if !m.checking && m.frame%16 < 8 {
		b.WriteString(stSel.Render("▌"))
	}
	b.WriteString("\n")
	switch {
	case m.checking:
		b.WriteString("\n" + m.spin() + " " + m.s("Спрашиваю Telegram…", "Asking Telegram…") + "\n")
	case m.inputErr != "":
		b.WriteString("\n" + stBad.Render("✗ ") + m.inputErr + "\n")
	}
	b.WriteString("\n" + stDim.Render(m.s("Токен как пароль от бота: никому его не показывай. Он хранится только на этом компьютере.",
		"The token is the bot's password: never show it to anyone. It is kept only on this computer.")))
	b.WriteString("\n" + stDim.Render(m.s("Enter - дальше · Esc - назад · Ctrl+U - стереть", "Enter - continue · Esc - back · Ctrl+U - clear")))
	return stBox.Render(b.String())
}

func (m Model) viewKey() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Большие файлы одним куском", "Big files in one piece")) + "\n\n")
	b.WriteString(m.s("Сейчас Telegram берёт от бота до 50 МБ, остальное бот режет на части.\nС ключом приложения он пришлёт до 2000 МБ одним файлом. Ключ бесплатный:",
		"Now Telegram takes up to 50 MB from the bot, the rest comes in parts.\nWith an app key it sends up to 2000 MB as one file. The key is free:") + "\n\n")
	for i, s := range []string{
		m.s("Открой сайт Telegram и войди по своему номеру:", "Open the Telegram site and log in with your number:") + "\n     " + link("https://my.telegram.org/apps"),
		m.s("Название любое латиницей, например mydownloader, платформа Bot / Server.", "Any title in Latin letters, like mydownloader, platform Bot / Server."),
		m.s("Сайт покажет App api_id и App api_hash. Скопируй их сюда по очереди.", "The site shows App api_id and App api_hash. Copy them here one by one."),
	} {
		fmt.Fprintf(&b, "  %s %s\n", stSel.Render(fmt.Sprintf("%d.", i+1)), s)
	}
	b.WriteString("\n")
	typed := string(m.input)
	if m.keyID == "" {
		b.WriteString(m.s("Вставь api_id (цифры):", "Paste api_id (digits):") + "\n")
	} else {
		b.WriteString(stOK.Render("✓ ") + "api_id " + m.keyID + "\n" + m.s("Вставь api_hash (32 знака):", "Paste api_hash (32 characters):") + "\n")
		typed = strings.Repeat("•", min(len(m.input), 40))
	}
	b.WriteString("  " + stSel.Render("› ") + typed)
	if !m.checking && m.frame%16 < 8 {
		b.WriteString(stSel.Render("▌"))
	}
	b.WriteString("\n")
	switch {
	case m.checking:
		b.WriteString("\n" + m.spin() + " " + m.s("Проверяю ключ у Telegram…", "Checking the key with Telegram…") + "\n")
	case m.inputErr != "":
		b.WriteString("\n" + stBad.Render("✗ ") + m.inputErr + "\n")
	}
	b.WriteString("\n" + stDim.Render(m.s("Ключ хранится только на этом компьютере, никому его не показывай.", "The key is kept only on this computer, never show it to anyone.")))
	b.WriteString("\n" + stDim.Render(m.s("Enter - дальше · Esc - назад · Ctrl+U - стереть", "Enter - continue · Esc - back · Ctrl+U - clear")))
	return stBox.Render(b.String())
}

// maskToken shows the bot number and hides the secret part.
func maskToken(t string) string {
	id, rest, ok := strings.Cut(t, ":")
	if !ok {
		return t
	}
	n := len([]rune(rest))
	if n > 40 {
		n = 40
	}
	return id + ":" + strings.Repeat("•", n)
}

func (m Model) viewOwner() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Шаг 2 из 2 · кто хозяин", "Step 2 of 2 · who is the owner")) + "\n\n")
	b.WriteString(stOK.Render("✓ ") + m.s("Бот найден: ", "Bot found: ") + stSel.Render(m.bot.FirstName) + " @" + m.bot.Username + "\n\n")
	if m.owner == nil {
		b.WriteString(m.s("Открой своего бота и нажми «Старт» (или отправь /start):", "Open your bot and tap Start (or send /start):") + "\n")
		b.WriteString("  " + link("https://t.me/"+m.bot.Username) + "\n\n")
		b.WriteString(m.s("Так я узнаю твой Telegram ID, вводить его не нужно.\nБот будет отвечать только тебе.", "This is how I learn your Telegram ID, no need to type it.\nThe bot will answer only you.") + "\n\n")
		if m.inputErr != "" {
			b.WriteString(stBad.Render("✗ ") + m.inputErr + "\n\n")
		} else {
			b.WriteString(m.spin() + " " + m.s("Жду «Старт»…", "Waiting for Start…") + "\n\n")
		}
		b.WriteString(stDim.Render(m.s("Esc - назад", "Esc - back")))
		return stBox.Render(b.String())
	}
	who := m.owner.FirstName
	if m.owner.Username != "" {
		who += " @" + m.owner.Username
	}
	b.WriteString(m.s("«Старт» нажал: ", "Start was tapped by: ") + stSel.Render(who) + stDim.Render(fmt.Sprintf("  (ID %d)", m.owner.ID)) + "\n\n")
	b.WriteString(m.s("Это ты?", "Is this you?") + "\n\n")
	b.WriteString(stDim.Render(m.s("Enter - да, это я · n - нет, ждать другого · Esc - назад", "Enter - yes, it is me · n - no, wait for another · Esc - back")))
	return stBox.Render(b.String())
}

func (m Model) accessName(a string) string {
	switch a {
	case config.AccessList:
		return m.s("ты и выбранные люди", "you and chosen people")
	case config.AccessAll:
		return m.s("все", "everyone")
	}
	return m.s("только ты", "only you")
}

func (m Model) viewAccess() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Кто будет пользоваться ботом?", "Who will use the bot?")) + "\n\n")
	opts := [][3]string{
		{m.s("Только я", "Only me"), m.s("бот молча не замечает всех остальных", "the bot silently ignores everyone else"), ""},
		{m.s("Я и выбранные люди", "Me and chosen people"), m.s("семья, друзья: каждого подписываешь сам", "family, friends: you write a note for each"), ""},
		{m.s("Все", "Everyone"), m.s("любой, кто найдёт бота, качает через твой компьютер и интернет", "anyone who finds the bot downloads through your computer and internet"), ""},
	}
	for i, o := range opts {
		b.WriteString(m.item(i == m.cur, fmt.Sprintf("%d  %s", i+1, o[0]), o[1]))
	}
	b.WriteString("\n" + m.s("Настройки бота в любом случае меняешь только ты.\nПотом всё это меняется в самом боте: /settings → Кто пользуется.",
		"Only you can change the bot settings either way.\nYou can change all this later in the bot: /settings → Who may use it.") + "\n\n")
	b.WriteString(stDim.Render(m.s("↑/↓ · Enter - выбрать · Esc - назад", "↑/↓ · Enter - choose · Esc - back")))
	return stBox.Render(b.String())
}

func (m Model) viewPeople() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Кого пустить", "Who to let in")) + "\n\n")
	b.WriteString(m.s("Если знаешь Telegram ID, впиши его и подпись, кто это, и нажми Enter:", "If you know a Telegram ID, type it with a note about who it is and press Enter:") + "\n")
	b.WriteString(stDim.Render(m.s("  например: 123456789 Мама", "  like: 123456789 Mom")) + "\n\n")
	if len(m.people) > 0 {
		for _, p := range m.people {
			fmt.Fprintf(&b, "  %s %s  %s\n", stOK.Render("✓"), p.Note, stDim.Render(fmt.Sprint(p.ID)))
		}
		b.WriteString("\n")
	}
	b.WriteString("  " + stSel.Render("› ") + string(m.input))
	if m.frame%16 < 8 {
		b.WriteString(stSel.Render("▌"))
	}
	b.WriteString("\n")
	if m.inputErr != "" {
		b.WriteString("\n" + stBad.Render("✗ ") + m.inputErr + "\n")
	}
	b.WriteString("\n" + m.s("ID не знаешь? Не страшно: после установки в боте /settings → Кто пользуется →\nВыбрать из контактов. Там ID не нужен, подпись тоже пишешь сам.",
		"Do not know the ID? No problem: after the install, in the bot /settings → Who may use it →\nPick from contacts. No ID needed there, and you write the note yourself too.") + "\n\n")
	b.WriteString(stDim.Render(m.s("Пустой Enter - дальше · Backspace на пустой строке - убрать последнего · Esc - назад",
		"Empty Enter - continue · Backspace on an empty line - remove the last · Esc - back")))
	return stBox.Render(b.String())
}

func (m Model) viewKeep() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Сколько хранить большие файлы?", "How long to keep big files?")) + "\n\n")
	b.WriteString(m.s("Пока скачанный файл лежит на компьютере, под ним работают кнопки:\nобрезать, кружок, гифка, достать звук. Это только про файлы больше 20 МБ,\nостальные Telegram отдаёт боту сам.",
		"While a downloaded file is on this computer, its buttons work:\ncut, circle, GIF, get the sound. Only for files over 20 MB,\nTelegram gives the smaller ones back to the bot.") + "\n\n")
	var opts [][2]string
	for _, h := range config.KeepChoices {
		opts = append(opts, [2]string{config.KeepName(h, m.lang), ""})
	}
	opts = append(opts, [2]string{m.s("Свой срок", "Your own"), m.s("от часа до 30 дней", "from an hour to 30 days")},
		[2]string{m.s("Не хранить", "Do not keep"), m.s("удалять сразу после отправки", "delete right after sending")})
	for i, o := range opts {
		b.WriteString(m.item(i == m.cur, fmt.Sprintf("%d  %s", i+1, o[0]), o[1]))
	}
	b.WriteString("\n" + m.s("Займёт не больше 5 ГБ. Потом меняется в боте: /settings → Хранение файлов.",
		"Takes 5 GB at most. You can change it later in the bot: /settings → Keeping files.") + "\n\n")
	b.WriteString(stDim.Render(m.s("↑/↓ · Enter - выбрать · Esc - назад", "↑/↓ · Enter - choose · Esc - back")))
	return stBox.Render(b.String())
}

func (m Model) viewKeepOwn() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Свой срок", "Your own time")) + "\n\n")
	b.WriteString(m.s("Например: 6 часов, 3 дня, 2 недели", "Like: 6 hours, 3 days, 2 weeks") + "\n\n")
	b.WriteString("  " + stSel.Render("› ") + string(m.input))
	if m.frame%16 < 8 {
		b.WriteString(stSel.Render("▌"))
	}
	b.WriteString("\n")
	if m.inputErr != "" {
		b.WriteString("\n" + stBad.Render("✗ ") + m.inputErr + "\n")
	}
	b.WriteString("\n" + stDim.Render(m.s("Enter - дальше · Esc - назад", "Enter - continue · Esc - back")))
	return stBox.Render(b.String())
}

func (m Model) viewConfirm() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Всё готово к установке", "Ready to install")) + "\n\n")
	l := m.layout
	rows := [][2]string{
		{m.s("Бот", "Bot"), "@" + m.bot.Username},
		{m.s("Хозяин", "Owner"), fmt.Sprintf("%s (ID %d)", m.owner.FirstName, m.owner.ID)},
		{m.s("Язык бота", "Bot language"), map[string]string{"ru": "Русский", "en": "English"}[m.lang]},
		{m.s("Доступ", "Access"), m.accessName(m.access)},
		{m.s("Большие файлы", "Big files"), config.KeepName(m.keep, m.lang)},
		{m.s("Программа", "Program"), l.App},
		{m.s("Настройки", "Settings"), l.State},
	}
	for _, r := range rows {
		fmt.Fprintf(&b, "  %-12s %s\n", stDim.Render(r[0]), r[1])
	}
	if m.access == config.AccessList {
		for _, p := range m.people {
			fmt.Fprintf(&b, "  %-12s • %s %s\n", "", p.Note, stDim.Render(fmt.Sprint(p.ID)))
		}
	}
	b.WriteString("\n" + m.s("Скачаю с официальных страниц и сверю контрольные суммы:\n  yt-dlp, deno, ffmpeg (около 200 МБ)", "I will download from the official pages and check the sums:\n  yt-dlp, deno, ffmpeg (about 200 MB)") + "\n")
	b.WriteString(m.s("Бот запустится сам и будет включаться вместе с компьютером.", "The bot will start by itself and come up with the computer.") + "\n\n")
	b.WriteString(stDim.Render(m.s("Enter - установить · Esc - отмена", "Enter - install · Esc - cancel")))
	return stBox.Render(b.String())
}

func (m Model) viewRemove() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stBad.Render(m.s("Удалить butterflyNET с этого компьютера?", "Remove butterflyNET from this computer?")) + "\n\n")
	b.WriteString(m.s("Остановлю бота, уберу автозапуск, удалю программы, настройки и токен.\nСам бот в Telegram останется: удалить его можно в @BotFather командой /deletebot.",
		"I will stop the bot, remove autostart, delete the programs, settings and token.\nThe Telegram bot itself stays: delete it in @BotFather with /deletebot.") + "\n\n")
	b.WriteString(stDim.Render(m.s("y - удалить · n - назад", "y - remove · n - back")))
	return stBox.Render(b.String())
}

func (m Model) viewRunning() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	title := m.s("Идёт установка, подожди", "Installing, please wait")
	switch m.mode {
	case "remove":
		title = m.s("Удаляю", "Removing")
	case "update":
		title = m.s("Обновляю", "Updating")
	}
	fmt.Fprintf(&b, "%s %s\n\n", m.spin(), title)
	for _, s := range m.steps {
		b.WriteString(m.stepLine(s) + "\n")
	}
	return stBox.Render(b.String())
}

func (m Model) stepLine(s app.Step) string {
	name := m.s(s.RU, s.EN)
	note, text := "", s.Note
	if s.NoteEN != "" {
		text = m.s(s.Note, s.NoteEN)
	}
	if text != "" {
		note = "  " + stDim.Render(firstLine(text, 60))
	}
	switch s.State {
	case app.Running:
		return fmt.Sprintf(" %s %s%s", m.spin(), name, note)
	case app.Done:
		return fmt.Sprintf(" %s %s%s", stOK.Render("✓"), name, note)
	case app.Skipped:
		return fmt.Sprintf(" %s %s", stDim.Render("·"), stDim.Render(name))
	case app.Failed:
		return fmt.Sprintf(" %s %s", stBad.Render("✗"), name)
	}
	return fmt.Sprintf("   %s", stDim.Render(name))
}

func firstLine(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}

func (m Model) viewResult() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	for _, s := range m.steps {
		b.WriteString(m.stepLine(s) + "\n")
	}
	b.WriteString("\n")
	if m.err != nil {
		b.WriteString(stBad.Render(m.s("Не получилось.", "It did not work.")) + "\n\n")
		for _, s := range m.steps {
			if s.State == app.Failed && s.Note != "" {
				b.WriteString(s.Note + "\n")
			}
		}
		b.WriteString("\n" + m.s("Запусти эту же команду ещё раз: готовые шаги повторно не делаются.\nЕсли не помогло, выбери «Диагностика».",
			"Run the same command again: finished steps are not redone.\nIf that does not help, choose Diagnostics.") + "\n\n")
	} else {
		switch m.mode {
		case "install":
			b.WriteString(stOK.Render(m.s("Готово! Бот работает.", "Done! The bot is running.")) + "\n\n")
			b.WriteString(m.s("Кидай ему ссылки:", "Send it links:") + "  " + link("https://t.me/"+m.bot.Username) + "\n\n")
			b.WriteString(m.s("Имя, описание, аватарку, язык и кому ещё можно пользоваться,\nменяй прямо в боте: команда /settings.",
				"Change the name, description, avatar, language and who else may use it\nright in the bot: the /settings command.") + "\n")
			b.WriteString(m.s("yt-dlp бот обновляет сам. Для обновления всего остального или удаления\nзапусти эту же команду ещё раз.",
				"The bot updates yt-dlp by itself. To update everything else or remove it,\nrun the same command again.") + "\n\n")
		case "update":
			if m.restarted {
				b.WriteString(stOK.Render(m.s("Обновлено, бот перезапущен.", "Updated, the bot restarted.")) + "\n\n")
			} else {
				b.WriteString(stOK.Render(m.s("Всё уже свежее, бот работает как работал.", "Everything is already fresh, the bot keeps running.")) + "\n\n")
			}
		case "restart":
			b.WriteString(stOK.Render(m.s("Бот перезапущен.", "The bot restarted.")) + "\n\n")
		case "token":
			b.WriteString(stOK.Render(m.s("Токен заменён, бот перезапущен.", "The token is replaced, the bot restarted.")) + "\n\n")
		case "bigfiles":
			b.WriteString(stOK.Render(m.s("Готово: до 2000 МБ приходит одним файлом.", "Done: up to 2000 MB comes as one file.")) + "\n\n")
		case "remove":
			b.WriteString(stOK.Render(m.s("butterflyNET удалён с этого компьютера.", "butterflyNET is removed from this computer.")) + "\n\n")
		}
	}
	b.WriteString(stDim.Render(m.s("Enter - меню · q - выход", "Enter - menu · q - quit")))
	return stBox.Render(b.String())
}

func (m Model) viewDoctor() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(stTitle.Render(m.s("Диагностика", "Diagnostics")) + stDim.Render(m.s("  ничего не меняет, токен не показывает", "  changes nothing, never shows the token")) + "\n\n")
	if m.doc == nil {
		b.WriteString(m.spin() + " " + m.s("Смотрю…", "Looking…"))
		return stBox.Render(b.String())
	}
	for _, c := range m.doc {
		mark := stOK.Render("✓")
		if !c.OK {
			mark = stBad.Render("✗")
		}
		fmt.Fprintf(&b, " %s %s  %s\n", mark, m.s(c.RU, c.EN), stDim.Render(firstLine(c.Note, 50)))
	}
	if m.docLogs != "" {
		b.WriteString("\n" + stDim.Render(m.s("Последние строки журнала бота:", "Last lines of the bot log:")) + "\n")
		for _, l := range strings.Split(m.docLogs, "\n") {
			b.WriteString(stDim.Render("  "+firstLine(l, m.w-10)) + "\n")
		}
	}
	b.WriteString("\n" + stDim.Render(m.s("Enter - меню · q - выход", "Enter - menu · q - quit")))
	return stBox.Render(b.String())
}
