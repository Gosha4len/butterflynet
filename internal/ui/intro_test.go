package ui

import (
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

// The picture fills every window exactly: a cell too many would wrap and break the whole screen.
func TestIntroFitsEveryWindow(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {20, 5}, {40, 60}, {80, 24}, {100, 32}, {260, 20}, {230, 70}} {
		for _, colors := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI} {
			m := New(Options{Lang: "ru"})
			m.w, m.h, m.colors = size[0], size[1], colors
			for m.frame = 0; m.frame < introFrames; m.frame += 19 {
				if n := len(m.introScreen()); n != m.w*m.h {
					t.Fatalf("%v frame %d: %d cells", size, m.frame, n)
				}
			}
		}
	}
}

// The emblem is in the program and can be read: without it the intro would be an empty night.
func TestIntroShowsTheEmblem(t *testing.T) {
	m := New(Options{Lang: "en"})
	m.w, m.h, m.frame, m.colors = 100, 32, wingsEnd-40, colorprofile.TrueColor
	s := letters(m.introScreen())
	if n := strings.Count(s, "▄") + strings.Count(s, "▖"); n < 300 {
		t.Fatalf("only %d blocks of glass", n)
	}
	m.colors = colorprofile.ANSI // sixteen colours: made of code
	if s = letters(m.introScreen()); strings.ContainsAny(s, "▄▖▌▀") {
		t.Fatal("glass in sixteen colours")
	}
}

// The wings go up twice and then lie still: a third, weaker beat looked like a mistake.
func TestWingsBeatTwice(t *testing.T) {
	tip := func(f int) float64 {
		p := wingPose(float64(f) / fps)
		p.tilt, p.heading, p.y = 0, 0, 0
		row := p.wing(1)[knotsDown/2]
		return row[len(row)-1].v.z
	}
	ups := 0
	for f := 1; f < wingsEnd-studioEnd; f++ {
		if tip(f) > 0.05 && tip(f) > tip(f-1) && tip(f) >= tip(f+1) {
			ups++
			t.Logf("up at frame %d: %.2f", f, tip(f))
		}
	}
	if ups != 2 {
		t.Fatalf("%d beats", ups)
	}
	if z := tip(wingsEnd - studioEnd); z > 0.001 || z < -0.001 {
		t.Fatalf("the emblem is not flat at the end: %.3f", z)
	}
}

func letters(cells []icell) string {
	var b strings.Builder
	for _, c := range cells {
		b.WriteRune(c.ch)
	}
	return b.String()
}

// What is sent from picture to picture adds up to the last picture, with no
// scrolling and no wiping: a terminal does both in a colour of its own.
func TestIntroSendsOnlyChanges(t *testing.T) {
	m := New(Options{Lang: "en"})
	m.w, m.h, m.colors = 90, 30, colorprofile.TrueColor
	var on []icell
	for m.frame = studioEnd + 60; m.frame < introFrames; m.frame += 9 {
		var b strings.Builder
		now := m.introScreen()
		on = m.changes(&b, on, now)
		for i := range now {
			if !now[i].looksLike(on[i]) {
				t.Fatalf("frame %d cell %d: %+v, want %+v", m.frame, i, on[i], now[i])
			}
		}
		for _, seq := range strings.Split(b.String(), "\x1b[")[1:] {
			if end := strings.IndexFunc(seq, unicode.IsLetter); !strings.ContainsRune("mHC", rune(seq[end])) {
				t.Fatalf("frame %d sends %q", m.frame, seq[:end+1])
			}
		}
	}
}

// A terminal that is behind gets no more pictures until it answers; one that never answers gets them all.
func TestIntroWaitsForTheTerminal(t *testing.T) {
	m := New(Options{Lang: "en"})
	m.w, m.h = 60, 20
	for range 4 {
		if m.introPaint() == nil {
			t.Fatal("a silent terminal must get every picture")
		}
	}
	m.introMsg(tea.CursorPositionMsg{})
	if m.introPaint() != nil {
		t.Fatal("three pictures are not answered yet")
	}
	m.introMsg(tea.CursorPositionMsg{})
	m.introMsg(tea.CursorPositionMsg{})
	if m.introPaint() == nil {
		t.Fatal("the terminal has caught up")
	}
}

// A terminal that draws with the processor paints each stretch of one colour on
// its own: too many of them, or too many stars, and the intro stumbles.
func TestIntroIsCheapToDraw(t *testing.T) {
	m := New(Options{Lang: "en"})
	m.w, m.h, m.colors = 158, 51, colorprofile.TrueColor
	seen := func(c icell) rgb { // the whole cell from afar
		if !isBlock(c.ch) {
			return c.bg
		}
		return mix(c.bg, c.c, inked(c.ch)/8)
	}
	most, worst := 0, 0.0
	for m.frame = studioEnd; m.frame < introFrames; m.frame += 9 {
		whole := m.introScreen()
		cheap := thrift(whole, m.w, priceLow)
		runs, stars, off := 0, 0, 0.0
		for i, c := range cheap {
			if i%m.w == 0 || c.bg != cheap[i-1].bg || c.ch != ' ' && c.c != cheap[i-1].c {
				runs++
			}
			if strings.ContainsRune("✦✧⋆", c.ch) {
				stars++
			}
			if c.top && (c.ch != whole[i].ch || c.c.apart(whole[i].c) > 12) {
				t.Fatalf("frame %d: the letter %c lost its colour: %v, want %v", m.frame, c.ch, c.c, whole[i].c)
			}
			off += seen(c).apart(seen(whole[i]))
		}
		if runs > 1700 || stars > 150 {
			t.Errorf("frame %d: %d stretches, %d stars", m.frame, runs, stars)
		}
		if off /= float64(len(cheap)); off > 8 { // at 6 no difference is seen side by side
			t.Errorf("frame %d: the colours are off by %.1f", m.frame, off)
		}
		most, worst = max(most, runs), max(worst, off)
	}
	t.Logf("at most %d stretches, colours off by %.1f", most, worst)
}
