package ui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// The picture fits every window exactly: a longer line would wrap and break the whole screen.
func TestIntroFitsEveryWindow(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {20, 5}, {40, 60}, {80, 24}, {100, 32}, {260, 20}, {230, 70}} {
		for _, colors := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI} {
			m := New(Options{Lang: "ru"})
			m.w, m.h, m.colors = size[0], size[1], colors
			for m.frame = 0; m.frame < introFrames; m.frame += 9 {
				lines := strings.Split(m.viewIntro(), "\n")
				if len(lines) > max(m.h, 2) {
					t.Fatalf("%v frame %d: %d lines", size, m.frame, len(lines))
				}
				for i, l := range lines[:len(lines)-1] {
					if w := lipgloss.Width(l); w != m.w {
						t.Fatalf("%v frame %d line %d: %d wide", size, m.frame, i, w)
					}
				}
			}
		}
	}
}

// The emblem is in the program and can be read: without it the intro would be an empty night.
func TestIntroShowsTheEmblem(t *testing.T) {
	m := New(Options{Lang: "en"})
	m.w, m.h, m.frame, m.colors = 100, 32, wingsEnd-20, colorprofile.TrueColor
	s := m.viewIntro()
	if n := strings.Count(s, "▌") + strings.Count(s, "▀"); n < 300 {
		t.Fatalf("only %d blocks of glass", n)
	}
	m.colors = colorprofile.ANSI // sixteen colours: made of code
	if s = m.viewIntro(); strings.ContainsAny(s, "▌▀▚") {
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
