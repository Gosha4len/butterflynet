package bot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Gosha4len/butterflynet/internal/config"
)

func TestPrivacy(t *testing.T) {
	t.Parallel()
	b := &Bot{cfg: &Config{Work: filepath.Join(t.TempDir(), "jobs")}, settings: &config.Settings{Owner: 1}}
	ru, en := withLang(context.Background(), "ru"), withLang(context.Background(), "en")
	if s := b.privacyText(ru); !strings.Contains(s, "сразу после отправки") || !strings.Contains(s, "не Telegram") {
		t.Error(s)
	}
	b.settings.KeepHours = 24
	for _, s := range []string{b.privacyText(ru), b.privacyText(en)} {
		if !strings.Contains(s, "24") || strings.Contains(s, "%!") || strings.ContainsAny(s, "\u2013\u2014") || len([]rune(s)) > 4000 {
			t.Error(s)
		}
	}
	os.MkdirAll(b.keepDir(), 0o700)
	for _, c := range []int64{5, 55} {
		os.WriteFile(b.keepPath(c, 9), []byte("x"), 0o600)
	}
	b.dropKept(5)
	if fileExists(b.keepPath(5, 9)) || !fileExists(b.keepPath(55, 9)) {
		t.Error("only the files of this person must go")
	}
}
