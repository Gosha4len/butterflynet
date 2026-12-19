// Package ui is the installer screen in the terminal: start animation, language, menu,
// making the bot in @BotFather step by step, finding the owner by /start, progress and result.
package ui

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/OWNER/ghmnet/internal/app"
	"github.com/OWNER/ghmnet/internal/config"
	"github.com/OWNER/ghmnet/internal/service"
	"github.com/OWNER/ghmnet/internal/setup"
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
	scConfirm
	scRunning
	scResult
	scDoctor
	scRemove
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
	{"token", "Сменить токен", "Change the token", "если токен попал не туда или бот новый", "if the token leaked or the bot is new"},
	{"doctor", "Диагностика", "Diagnostics", "посмотреть, что не так, ничего не меняя", "see what is wrong, changing nothing"},
	{"remove", "Удалить", "Remove", "убрать GHM Net с этого компьютера", "take GHM Net off this computer"},
}

type Model struct {
	opt    Options
	lang   string
	layout config.Layout
	scr    screen
	w, h   int
	frame  int
	cur    int
	mode   string

	installed bool
	checkErr  string

	input    []rune
	inputErr string
	checking bool
	token    string
	bot      *setup.BotInfo
	owner    *setup.Person
	cancel   context.CancelFunc
	access   string
	people   []config.Person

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
type ownerMsg struct {
	p   *setup.Person
	err error
}
type eventMsg app.Event
type doneMsg struct{ err error }
type doctorMsg struct {
	checks []app.Check
	logs   string
}

const introFrames = 42

func New(o Options) Model {
	l, _ := config.Detect()
	m := Model{opt: o, lang: o.Lang, layout: l, scr: scIntro, w: 80, h: 24}
	m.installed = app.Installed(l)
	if o.NoAnim {
		m.scr = m.afterIntro()
	}
	return m
}

func (m Model) afterIntro() screen {
	if m.opt.AskLang {
		return scLang
	}
	return scMenu
}

func tick() tea.Cmd {
	return tea.Tick(55*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func listen(ch chan tea.Msg) tea.Cmd { return func() tea.Msg { return <-ch } }

func (m Model) Init() tea.Cmd { return tick() }

func (m Model) s(ru, en string) string {
	if m.lang == "en" {
		return en
	}
	return ru
}

// ---------- updates ----------

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		m.frame++
		if m.scr == scIntro && m.frame >= introFrames {
			m.scr = m.afterIntro()
		}
		return m, tick()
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
	case doneMsg:
		m.err = msg.err
		m.scr = scResult
		m.installed = app.Installed(m.layout)
		return m, nil
	case doctorMsg:
		m.doc, m.docLogs = msg.checks, msg.logs
		return m, nil
	case tea.PasteMsg:
		if m.scr == scPeople {
			m.input = append(m.input, []rune(strings.TrimSpace(msg.Content))...)
			m.inputErr = ""
		} else if m.scr == scToken && !m.checking {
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
		m.scr = m.afterIntro()
	case scLang:
		switch key {
		case "up", "down", "k", "j", "tab":
			m.cur = 1 - m.cur
		case "1":
			m.lang, m.scr, m.cur = "ru", scMenu, 0
		case "2":
			m.lang, m.scr, m.cur = "en", scMenu, 0
		case "enter":
			m.lang = []string{"ru", "en"}[m.cur]
			m.scr, m.cur = scMenu, 0
			if m.installed {
				m.cur = 1
			}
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
				m.scr = scConfirm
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
				m.scr, m.inputErr = scConfirm, ""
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
			m.scr, m.cur, m.err = scMenu, 0, nil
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
		if (id == "update" || id == "token") && !app.Installed(m.layout) {
			return checkedMsg{fmt.Errorf("%s", m.s("GHM Net здесь ещё не установлен, выбери «Установить».", "GHM Net is not installed here yet, choose Install."))}
		}
		return checkedMsg{app.CheckNet(context.Background())}
	}
}

func (m Model) afterChecks() (tea.Model, tea.Cmd) {
	switch m.mode {
	case "update":
		return m.startRun()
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
	m.scr = scRunning
	m.events = make(chan tea.Msg, 64)
	ch, l := m.events, m.layout
	emit := func(e app.Event) { ch <- eventMsg(e) }
	var work func() error
	switch m.mode {
	case "install":
		m.steps = app.InstallSteps(false)
		plan := &app.Plan{Lang: m.lang, Token: m.token, Bot: m.bot, Owner: m.owner, Access: m.access, People: m.people}
		work = func() error { return app.Install(context.Background(), l, plan, emit) }
	case "update":
		m.steps = app.InstallSteps(true)
		work = func() error { return app.Install(context.Background(), l, nil, emit) }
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
	case "remove":
		m.steps = app.RemoveSteps()
		work = func() error { return app.Remove(l, emit) }
	}
	go func() { ch <- doneMsg{work()} }()
	return m, listen(ch)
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
		body = m.viewIntro()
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
	}
	v := tea.NewView(body)
	v.AltScreen = true
	return v
}

func (m Model) header() string {
	return stTitle.Render("GHM Net") + stDim.Render("  "+app.Version)
}

// The intro: lines of what a downloader prints run across the screen while the name is typed in the middle.
var codeWords = []string{"[youtube]", "[instagram]", "[soundcloud]", "[pinterest]", "format=137+140", "1080p", "720p", "avc1", "opus", "m4a",
	"320k", "frag", "merge", "ffmpeg", "mp4", "-x", "--audio-quality", "dash", "hls", "itag=251", "id3v2", "cover", "eta", "MiB/s", "[tiktok]", "[yandexmusic]", "[vk]", "[twitch]", "[twitter]"}

// The intro: wings made of what a downloader prints. Outside the wings the screen is empty,
// inside them the "code" keeps running; veins, eyespots and the edge are drawn brighter.
// The wings open from the body and beat, then the name is typed over the body.
func (m Model) viewIntro() string {
	rows := m.h - 2
	if rows < 6 {
		rows = 6
	}
	name := "GHM Net"
	const grow = 12 // frames for the wings to open
	shown := 0
	if m.frame > grow {
		shown = (m.frame - grow) * len(name) / (introFrames - grow - 8)
	}
	if shown > len(name) {
		shown = len(name)
	}
	// a terminal cell is about twice as tall as wide, so the box is 2.5 times wider than tall
	bh := rows
	bw := bh * 5 / 2
	if bw > m.w-2 {
		bw = m.w - 2
		bh = bw * 2 / 5
	}
	if bh < 10 || bw < 26 { // too small for the wings: just the name
		var b strings.Builder
		for i := 0; i < rows/2; i++ {
			b.WriteByte('\n')
		}
		b.WriteString(lipgloss.PlaceHorizontal(m.w, lipgloss.Center, stTitle.Render(name[:shown])))
		return b.String()
	}
	open := float64(m.frame) / grow
	if open > 1 {
		open = 1
	}
	beat := 1.0
	if m.frame > grow {
		beat = 0.9 + 0.1*math.Cos(float64(m.frame-grow)*0.45)
	}
	g := wingGeom{w: bw, h: bh, open: open, beat: beat}
	top := (rows - bh) / 2
	left := (m.w - bw) / 2
	mid := top + bh*11/20
	r := rand.New(rand.NewPCG(uint64(m.frame/2), 11))
	var b strings.Builder
	for y := 0; y < rows; y++ {
		var code strings.Builder
		for code.Len() < bw*2 {
			fmt.Fprintf(&code, "%s·%d%%·", codeWords[r.IntN(len(codeWords))], r.IntN(100))
		}
		src := []rune(code.String())
		var label []rune
		switch {
		case y == mid && shown > 0:
			t := " " + name[:shown]
			if shown < len(name) && m.frame%2 == 0 {
				t += "▌"
			}
			label = []rune(t + " ")
		case y == mid+1 && shown == len(name):
			label = []rune(" " + m.s("кидаешь ссылку, получаешь файл", "send a link, get the file") + " ")
		}
		lstart := (bw - len(label)) / 2
		var line strings.Builder
		line.WriteString(strings.Repeat(" ", max(left, 0)))
		var run []rune
		runStyle := -1
		flush := func() {
			if len(run) > 0 {
				line.WriteString(cellStyles[runStyle].Render(string(run)))
			}
			run = run[:0]
		}
		for x := 0; x < bw; x++ {
			st := g.at(x, y-top)
			if st == cWing && (g.at(x-1, y-top) == cOut || g.at(x+1, y-top) == cOut || g.at(x, y-top-1) == cOut || g.at(x, y-top+1) == cOut) {
				st = cEdge
			}
			ch := ' '
			switch st {
			case cWing, cEdge, cMark:
				ch = src[x%len(src)]
			case cBody:
				ch = '┃'
			}
			if label != nil && x >= lstart && x < lstart+len(label) {
				st, ch = cName, label[x-lstart]
			}
			if st != runStyle {
				flush()
				runStyle = st
			}
			run = append(run, ch)
		}
		flush()
		b.WriteString(line.String())
		b.WriteByte('\n')
	}
	b.WriteString(stDim.Render(m.s("любая клавиша - пропустить", "any key - skip")))
	return b.String()
}

// cell kinds of the intro picture
const (
	cOut  = iota // empty screen
	cWing        // running code
	cEdge        // the outline of a wing
	cMark        // veins and eyespots
	cBody        // body, head, antennae
	cName        // the name over the body
)

var cellStyles = map[int]lipgloss.Style{
	cOut:  lipgloss.NewStyle(),
	cWing: stCode,
	cEdge: lipgloss.NewStyle().Foreground(cAccent),
	cMark: lipgloss.NewStyle().Foreground(lipgloss.Color("#9BE8D8")),
	cBody: lipgloss.NewStyle().Foreground(cAccent).Bold(true),
	cName: lipgloss.NewStyle().Foreground(lipgloss.Color("#0B1F1C")).Background(cAccent).Bold(true),
}

type wingGeom struct {
	w, h       int
	open, beat float64
}

// at says what is drawn in cell (x, y). Coordinates go to -1..1 with y up; one unit is the same
// distance across and down, because the box is 2.5 cells wide per cell of height.
func (g wingGeom) at(x, y int) int {
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return cOut
	}
	X := (float64(x) + 0.5 - float64(g.w)/2) / (float64(g.w) / 2) * 1.25
	Y := (float64(g.h)/2-float64(y)-0.5)/(float64(g.h)/2)*0.8 + 0.02
	ax := math.Abs(X)
	cell := 1.25 / (float64(g.w) / 2) // the width of one cell in these units
	// body, head, antennae with knobs
	if ax < math.Max(0.035, cell*0.6) && Y > -0.62 && Y < 0.46 {
		return cBody
	}
	if math.Hypot(X, (Y-0.5)*1.1) < 0.075 {
		return cBody
	}
	// antennae: one cell per row, curving out from the head
	if t := (Y - 0.54) / 0.26; t >= 0 && t <= 1 {
		px := 0.05 + 0.2*t + 0.08*t*t
		if math.Abs(ax-px) <= cell/2 {
			return cBody
		}
	}
	if g.open <= 0 || ax < 0.075 {
		return cOut
	}
	// wings grow out of the body while opening and beat a little after
	s := (0.3 + 0.7*g.open) * g.beat
	u, v := ax/s, (Y+0.06)/(0.85*(0.3+0.7*g.open)) // a little lower and shorter, so the antennae stand free
	upper := superEllipse(u, v, 0.5, 0.34, 0.47, 0.5, -0.5, 2.4) || superEllipse(u, v, 0.8, 0.62, 0.2, 0.22, 0.6, 2)
	lower := superEllipse(u, v, 0.34, -0.36, 0.3, 0.36, 0.6, 2.2)
	if !upper && !lower {
		return cOut
	}
	// a clear cut between the upper and the lower wing
	if math.Abs(v-(-0.04-0.32*u)) < 0.03 {
		return cOut
	}
	// veins: thin lines from the shoulder
	ang := math.Atan2(v-0.02, u-0.06) * 180 / math.Pi
	dist := math.Hypot(u-0.06, v-0.02)
	veins := []float64{12, 38, 62}
	if lower {
		veins = []float64{-28, -58}
	}
	for _, a := range veins {
		if dist > 0.12 && math.Abs(ang-a)*math.Pi/180*dist < math.Max(0.018, cell*0.45) {
			return cMark
		}
	}
	// eyespots: rings near the outer edge
	if d := math.Hypot(u-0.62, v-0.44); upper && d > 0.075 && d < 0.115 {
		return cMark
	}
	if d := math.Hypot(u-0.38, v-0.46); lower && d > 0.05 && d < 0.085 {
		return cMark
	}
	return cWing
}

// superEllipse: inside a rounded rectangle-like ellipse centred at (cx, cy), radii (rx, ry), turned by a, power p.
func superEllipse(u, v, cx, cy, rx, ry, a, p float64) bool {
	du, dv := u-cx, v-cy
	c, sn := math.Cos(a), math.Sin(a)
	x := (du*c + dv*sn) / rx
	y := (-du*sn + dv*c) / ry
	return math.Pow(math.Abs(x), p)+math.Pow(math.Abs(y), p) <= 1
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
		b.WriteString(m.s("GHM Net уже стоит на этом компьютере.", "GHM Net is already on this computer.") + "\n\n")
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
	b.WriteString(stBad.Render(m.s("Удалить GHM Net с этого компьютера?", "Remove GHM Net from this computer?")) + "\n\n")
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
	note := ""
	if s.Note != "" {
		note = "  " + stDim.Render(firstLine(s.Note, 60))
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
			b.WriteString(stOK.Render(m.s("Обновлено, бот перезапущен.", "Updated, the bot restarted.")) + "\n\n")
		case "token":
			b.WriteString(stOK.Render(m.s("Токен заменён, бот перезапущен.", "The token is replaced, the bot restarted.")) + "\n\n")
		case "remove":
			b.WriteString(stOK.Render(m.s("GHM Net удалён с этого компьютера.", "GHM Net is removed from this computer.")) + "\n\n")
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
