package service

import (
	"strings"
	"testing"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// Без ключа в службе о нём ни слова (иначе systemd её не запустит), с ключом - одна строка.
func TestUnitAppKey(t *testing.T) {
	l := config.Home(t.TempDir())
	if u := Unit(l); strings.Contains(u, "appkey") || !strings.Contains(u, "\nStateDirectory=") {
		t.Fatal(u)
	}
	k, _ := config.ParseAppKey("12", strings.Repeat("a", 32))
	if err := config.WriteAppKey(l.KeyFile(), k); err != nil {
		t.Fatal(err)
	}
	if u := Unit(l); !strings.Contains(u, "\nLoadCredential=appkey:"+l.KeyFile()+"\nStateDirectory=") || strings.Contains(u, k.Hash) {
		t.Fatal(u)
	}
}
