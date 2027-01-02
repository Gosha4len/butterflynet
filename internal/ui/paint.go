package ui

import (
	"fmt"
	"image/color"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// The intro goes to the terminal past Bubble Tea's own drawing. That one saves
// bytes by scrolling parts of the screen, and a terminal fills the line it
// opens with its own background: pale stripes ran over the night. And it sends
// frames whether the terminal keeps up or not.

// screenful is what the intro knows about the terminal and what is on it.
type screenful struct {
	on       []icell // what the terminal shows now
	w        int
	full     int  // so many frames more are sent whole: at the start and after a resize
	waiting  int  // frames the terminal has not answered yet
	answers  bool // it does answer
	whole    bool // it can show a frame all at once (mode 2026); such terminals are fast and draw the blocks themselves
	lastSent time.Time
	price    float64 // see thrift; goes up while the terminal is behind
}

const (
	priceLow  = 30000.0 // up to here it looks the same as the whole picture
	priceHigh = 80000.0 // from here on the glass begins to look like patches
)

// pace is how many frame numbers go by between two pictures. Terminals that draw
// with the processor, like the one of macOS, need 30 to 50 ms for a picture:
// twenty even ones a second look smoother than thirty of which every third is lost.
func (s screenful) pace() int {
	if s.whole {
		return 2
	}
	return 3
}

// introTick wakes up for the next picture; the moments are counted from the start, so that they stay even.
func (m Model) introTick() tea.Cmd {
	d := time.Duration(m.shot.pace()) * time.Second / fps
	if !m.started.IsZero() {
		d -= time.Since(m.started) % d
	}
	return tea.Tick(d, func(time.Time) tea.Msg { return tickMsg{} })
}

// introNext moves the intro on by the clock: over a slow line pictures are left out, the intro does not get longer.
func (m *Model) introNext() {
	if m.started.IsZero() {
		m.started = time.Now()
	}
	step := m.shot.pace()
	past := int(time.Since(m.started) * fps / time.Second)
	m.frame = max(m.frame+1, past/step*step)
}

// introMsg takes what the terminal answers.
func (m *Model) introMsg(msg tea.Msg) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.shot.full = 3 // Bubble Tea wipes the screen some time after this message
	case tea.CursorPositionMsg:
		m.shot.answers, m.shot.waiting = true, max(m.shot.waiting-1, 0)
	case tea.ModeReportMsg:
		if msg.Mode == ansi.ModeSynchronizedOutput {
			// inside tmux it is tmux that answers, not the terminal
			m.shot.whole = (msg.Value.IsSet() || msg.Value.IsReset()) && os.Getenv("TMUX") == ""
		}
	}
}

// introPaint sends the picture, unless the terminal is still busy with the last two.
func (m *Model) introPaint() tea.Cmd {
	s := &m.shot
	if s.price == 0 {
		s.price = priceLow
	}
	if s.answers && s.waiting >= 2 && time.Since(s.lastSent) < time.Second {
		s.price = min(s.price*1.4, priceHigh)
		return nil
	}
	if s.waiting == 0 {
		s.price = max(s.price*0.97, priceLow)
	}
	var b strings.Builder
	if s.lastSent.IsZero() {
		b.WriteString(ansi.RequestModeSynchronizedOutput) // a terminal that does not know it may print a letter: the picture covers it
	}
	now := m.introScreen()
	if !s.whole && len(m.blocks()) > 0 {
		now = thrift(now, m.w, s.price)
	}
	if s.full > 0 || s.w != m.w || len(s.on) != len(now) {
		s.on, s.w, s.full = nil, m.w, max(s.full-1, 0)
	}
	if s.whole {
		b.WriteString(ansi.SetModeSynchronizedOutput)
	}
	s.on = m.changes(&b, s.on, now)
	if s.whole {
		b.WriteString(ansi.ResetModeSynchronizedOutput)
	}
	// "where is the cursor" is answered when all before it is drawn; not in the
	// first row, where the answer looks like the F3 key
	b.WriteString("\x1b[2;1H" + ansi.RequestCursorPositionReport)
	s.waiting++
	if time.Since(s.lastSent) > time.Second {
		s.waiting = 1
	}
	s.lastSent = time.Now()
	return tea.Raw(b.String())
}

// changes writes the cells of now that differ from old and returns what the screen shows after that.
func (m Model) changes(b *strings.Builder, old, now []icell) []icell {
	on := make([]icell, len(now))
	copy(on, old)
	b.WriteString("\x1b[0m")
	none := rgb{-9, -9, -9}
	fg, bg, bold := none, none, false // what the terminal writes with now
	line := false
	cx, cy := -1, -1
	for i, c := range now {
		if old != nil && c.looksLike(old[i]) {
			continue
		}
		x, y := i%m.w, i/m.w
		switch {
		case y == cy && x > cx && cx >= 0:
			fmt.Fprintf(b, "\x1b[%dC", x-cx)
		case y != cy || x != cx:
			fmt.Fprintf(b, "\x1b[%d;%dH", y+1, x+1)
		}
		var p []string
		if c.bold != bold {
			bold = c.bold
			p = append(p, map[bool]string{true: "1", false: "22"}[bold])
		}
		// fonts leave the last pixel under these empty too; a line under them closes it
		if l := !m.shot.whole && strings.ContainsRune("▄▂▆", c.ch) && c.c.apart(c.bg) > 24; l != line {
			line = l
			p = append(p, map[bool]string{true: "4", false: "24"}[l])
		}
		if c.ch != ' ' && !c.c.near(fg) {
			fg = c.c
			p = append(p, m.paint(fg, 30))
		}
		if !c.bg.near(bg) {
			bg = c.bg
			p = append(p, m.paint(bg, 40))
		}
		c.c, c.bg = fg, bg
		on[i] = c
		if len(p) > 0 {
			b.WriteString("\x1b[" + strings.Join(p, ";") + "m")
		}
		b.WriteRune(c.ch)
		cx, cy = x+1, y
		if c.ch > 0x2000 && (c.ch < 0x2580 || c.ch > 0x259f) || cx == m.w { // some terminals show a star two cells wide
			cx, cy = -1, -1
		}
	}
	b.WriteString("\x1b[0m")
	return on
}

// thrift makes a picture cheap for a terminal that draws with the processor. Such
// a terminal paints every stretch of one colour on its own, and for twice the
// time where block characters are in it; a picture of 2500 stretches took the
// one of macOS up to 0.3 s. Each row is cut into the stretches that change it
// least for what they cost: price is the error one stretch is worth, in squared
// steps of colour summed over the eight points of every cell.
func thrift(cells []icell, w int, price float64) []icell {
	lit := 0
	for _, c := range cells {
		if c.ch != ' ' || c.bg != colNight {
			lit++
		}
	}
	if lit < 400 { // the name and the studio are cheap as they are
		return cells
	}
	out := slices.Clone(cells)
	var wg sync.WaitGroup
	for y := 0; y+w <= len(out); y += w {
		wg.Go(func() { thriftRow(out[y:y+w], price) })
	}
	wg.Wait()
	return out
}

func thriftRow(row []icell, price float64) {
	type cut struct { // the best way to paint the row up to some cell; this is its last stretch
		cost   float64
		from   int
		flat   bool // only the background, no characters
		fg, bg rgb
	}
	best := make([]cut, len(row)+1)
	for j := range row {
		best[j+1].cost = math.Inf(1)
	}
	for i := range row {
		var all, fg, bg stretch
		flat := true
		for j := i; j < min(len(row), i+40); j++ {
			c := row[j]
			if c.bold != row[i].bold {
				break
			}
			if isBlock(c.ch) {
				n := inked(c.ch)
				fg.add(c.c, n)
				bg.add(c.bg, 8-n)
				all.add(c.c, n)
				all.add(c.bg, 8-n)
			} else {
				bg.add(c.bg, 8)
				all.add(c.bg, 8)
				switch {
				case c.top: // words keep their colours
					fg.add(c.c, 60)
					flat = false
				case c.ch != ' ':
					fg.add(c.c, 3)
					flat = false
				}
			}
			lost, lostFlat := fg.lost()+bg.lost(), all.lost()
			if cost := best[i].cost + lostFlat + price; flat && cost < best[j+1].cost {
				best[j+1] = cut{cost, i, true, rgb{}, all.mean()}
			}
			if cost := best[i].cost + lost + 2*price; fg.n > 0 && cost < best[j+1].cost {
				best[j+1] = cut{cost, i, false, fg.mean(), bg.mean()}
			}
			if min(lost, lostFlat) > 8*price { // longer ones only get worse
				break
			}
		}
	}
	for j := len(row); j > 0; j = best[j].from {
		b := best[j]
		for i := b.from; i < j; i++ {
			row[i].bg = b.bg
			if b.flat {
				row[i].ch = ' '
			} else {
				row[i].c = b.fg
			}
		}
	}
}

// stretch sums up the points that are to share one colour.
type stretch struct{ n, r, g, b, sq float64 }

func (s *stretch) add(c rgb, n float64) {
	n *= 1 + 12*max(0, 1-c.sum()/90) // in the night the eye sees a stripe first
	s.n += n
	s.r += c.r * n
	s.g += c.g * n
	s.b += c.b * n
	s.sq += (c.r*c.r + c.g*c.g + c.b*c.b) * n
}

// lost is the error when all of them take the mean.
func (s *stretch) lost() float64 {
	if s.n == 0 {
		return 0
	}
	return max(0, s.sq-(s.r*s.r+s.g*s.g+s.b*s.b)/s.n)
}

// mean is in steps of four: so more cells stay as they were in the last picture.
func (s *stretch) mean() rgb {
	one := func(v float64) float64 { return min(255, math.Round(v/s.n/4)*4) }
	return rgb{one(s.r), one(s.g), one(s.b)}
}

func isBlock(ch rune) bool { return ch >= '▀' && ch <= '▟' }

// inked is how many of the eight points of a cell a block fills.
func inked(ch rune) float64 {
	switch ch {
	case '▘', '▝', '▖', '▗', '▂':
		return 2
	case '▆':
		return 6
	}
	return 4
}

// looksLike: no eye tells the two cells from each other.
func (c icell) looksLike(o icell) bool {
	return c.ch == o.ch && c.bold == o.bold && c.bg.near(o.bg) && (c.ch == ' ' || c.c.near(o.c))
}

func (c rgb) near(o rgb) bool { return c.apart(o) < 3 }

func (c rgb) apart(o rgb) float64 {
	return max(math.Abs(c.r-o.r), math.Abs(c.g-o.g), math.Abs(c.b-o.b))
}

// paint is the colour as this terminal understands it; base is 30 for the letter and 40 for what is behind it.
func (m Model) paint(c rgb, base int) string {
	full := color.RGBA{uint8(c.r), uint8(c.g), uint8(c.b), 255}
	if m.colors == colorprofile.Unknown {
		return fmt.Sprintf("%d;2;%d;%d;%d", base+8, full.R, full.G, full.B)
	}
	switch v := m.colors.Convert(full).(type) {
	case color.RGBA:
		return fmt.Sprintf("%d;2;%d;%d;%d", base+8, v.R, v.G, v.B)
	case ansi.IndexedColor:
		return fmt.Sprintf("%d;5;%d", base+8, uint8(v))
	case ansi.BasicColor:
		if v > 7 {
			return fmt.Sprint(base + 60 + int(v) - 8)
		}
		return fmt.Sprint(base + int(v))
	}
	return fmt.Sprint(base + 9) // no colours at all
}

// The characters a cell can take and which of its 2 x 4 points they fill; bit 0
// is the top left point, bit 1 the one to the right of it, and so down.
var (
	blocksAll = []block{{'▀', 0x0f, false}, {'▌', 0x55, false}, {'▘', 0x05, false}, {'▝', 0x0a, false}, {'▖', 0x50, false}, {'▗', 0xa0, false}, {'▚', 0xa5, false}, {'▂', 0xc0, false}, {'▆', 0xfc, false}}
	// where the font draws them they often stop short of the top of the cell, and
	// the other colour shows there as a bright thread; these stand on the bottom
	blocksLow = []block{{'▄', 0xf0, false}, {'▖', 0x50, true}, {'▗', 0xa0, true}, {'▂', 0xc0, false}, {'▆', 0xfc, false}}
	// old consoles of Windows have only these in their font
	blocksOld = []block{{'▄', 0xf0, false}, {'▌', 0x55, false}}
)

type block struct {
	ch   rune
	mask uint8
	low  bool // a quarter that stands on the bottom of a cell
}

// The font of macOS has no stars: every one is fetched from another font, and that
// takes ten times as long as a dot. Where it matters one in fifteen stays a star.
var sparksCheap = []rune{'•', '·', '°', '·', '•', '·', '°', '·', '✦', '·', '•', '°', '·', '·', '°', '·', '•', '·', '°', '·', '•', '·', '✧', '·', '°', '•', '·', '·', '°', '·'}

func (m Model) sparks() []rune {
	if m.shot.whole {
		return sparkRunes
	}
	return sparksCheap
}

// blocks are the characters this terminal can show well. With sixteen colours or
// fewer there is nothing to draw glass with: the butterfly stays made of code.
func (m Model) blocks() []block {
	switch {
	case m.colors != colorprofile.Unknown && m.colors < colorprofile.ANSI256:
		return nil
	case m.shot.whole:
		return blocksAll
	case runtime.GOOS == "windows" && os.Getenv("WT_SESSION") == "":
		return blocksOld
	}
	return blocksLow
}
