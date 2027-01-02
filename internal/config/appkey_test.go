package config

import (
	"path/filepath"
	"testing"
)

func TestAppKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "etc", "appkey")
	k, ok := ParseAppKey(" 1234567 ", "0123456789ABCDEF0123456789abcdef")
	if !ok || WriteAppKey(p, k) != nil {
		t.Fatal("good key refused")
	}
	if got, err := ReadAppKey(p); err != nil || got != k {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range [][2]string{{"", ""}, {"12a", k.Hash}, {"-1", k.Hash}, {"12", "xyz"}, {"12", k.Hash + "0"}} {
		if _, ok := ParseAppKey(bad[0], bad[1]); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
