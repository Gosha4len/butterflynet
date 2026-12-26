package bot

import (
	"context"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.1.2", "v0.1.1", true},
		{"v0.2.0", "v0.1.9", true},
		{"v0.10.0", "v0.9.0", true},
		{"v0.1.1", "v0.1.1", false},
		{"v0.1.0", "v0.1.1", false},
		{"v0.1.2", "dev", false},
		{"", "v0.1.0", false},
		{"v1.0.0-rc1", "v0.9.0", true},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestPendingRelease(t *testing.T) {
	old := Version
	defer func() { Version = old }()
	Version = "v0.1.1"
	b := &Bot{}
	b.rel = releaseState{Latest: "v0.1.1"}
	if b.pendingRelease() != "" {
		t.Fatal("same version must not remind")
	}
	b.rel.Latest = "v0.1.2"
	if b.pendingRelease() != "v0.1.2" {
		t.Fatal("new version must remind")
	}
	b.rel.Seen = "v0.1.2" // нажал «Понятно»
	if b.pendingRelease() != "" {
		t.Fatal("seen version must not remind")
	}
	b.rel.Latest = "v0.1.3" // вышла следующая
	if b.pendingRelease() != "v0.1.3" {
		t.Fatal("the next version must remind again")
	}
	Version = "dev"
	if b.pendingRelease() != "" {
		t.Fatal("a dev build must not remind")
	}
}

func TestReleaseText(t *testing.T) {
	Version = "v0.1.1"
	s := releaseText(context.Background(), "v0.1.2")
	if !strings.Contains(s, "v0.1.2") || !strings.Contains(s, "releases/latest/download/install.") || strings.Contains(s, "\u2014") {
		t.Fatal(s)
	}
}
