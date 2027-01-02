package bot

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Gosha4len/butterflynet/internal/config"
	"github.com/Gosha4len/butterflynet/internal/whole"
)

type fakeWhole struct {
	err  error
	got  []whole.File
	rows int
}

func (f *fakeWhole) Send(_ context.Context, _ int64, x whole.File, kb [][]whole.Button, p func(a, b int64)) (int64, error) {
	p(1, 2)
	f.got, f.rows = append(f.got, x), len(kb)
	return 9, f.err
}

func TestWholeFile(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var said string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		said += string(body)
		mu.Unlock()
		io.WriteString(w, `{"ok":true,"result":{"message_id":5}}`)
	}))
	defer srv.Close()
	ctx := withLang(context.Background(), "ru")
	for _, c := range []struct {
		name string
		chat int64
		err  error
		sent int // сколько раз пробовали целиком
		skip int // не разрезали: файл в тесте ненастоящий
	}{{"целиком", 5, nil, 1, 0}, {"не вышло, идём частями", 5, errors.New("boom"), 1, 1}, {"группа", -5, nil, 0, 1}} {
		p := filepath.Join(t.TempDir(), "a.mp4")
		os.WriteFile(p, make([]byte, 3000), 0o600)
		f := &fakeWhole{err: c.err}
		b := &Bot{cfg: &Config{Work: t.TempDir(), FFmpeg: "/nonexistent", Limit: 1000}, tg: NewTG(srv.URL, "T"), whole: f,
			settings: &config.Settings{Owner: 1, Lang: "ru", KeepHours: 1}}
		if b.oneFile() != whole.Max {
			t.Error("limit")
		}
		rest, skipped, err := b.sendBig(ctx, c.chat, 2, []Item{{Path: p, Kind: "video", Title: "Ролик", Duration: 10, Width: 4}}, nil)
		if err != nil || len(rest) != 0 || len(f.got) != c.sent || len(skipped) != c.skip {
			t.Errorf("%s: %v %v %v %v", c.name, err, rest, skipped, f.got)
		}
		if c.sent > 0 && (f.rows == 0 || f.got[0].Width != 4) {
			t.Errorf("%s: %d rows, %+v", c.name, f.rows, f.got)
		}
	}
	if !strings.Contains(said, "одним файлом") {
		t.Error("nothing said about one file")
	}
}
