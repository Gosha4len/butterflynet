package whole

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// fakeTG складывает куски на диск, как это делает Telegram.
type fakeTG struct {
	mu    sync.Mutex
	out   *os.File
	total int
	parts map[int]bool
	sent  *tg.MessagesSendMediaRequest
}

func (f *fakeTG) Invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r := in.(type) {
	case *tg.UploadSaveBigFilePartRequest:
		f.parts[r.FilePart], f.total = true, r.FileTotalParts
		if _, err := f.out.WriteAt(r.Bytes, int64(r.FilePart)*512<<10); err != nil {
			return err
		}
		out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
	case *tg.UploadSaveFilePartRequest: // обложка
		out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
	case *tg.MessagesSendMediaRequest:
		if err := r.Encode(&bin.Buffer{}); err != nil { // в настоящий Telegram уйдёт именно это
			return err
		}
		f.sent = r
		out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{
			&tg.UpdateMessageID{ID: 77, RandomID: r.RandomID},
			&tg.UpdateNewMessage{Message: &tg.Message{ID: 77, PeerID: &tg.PeerUser{UserID: 5}}}}}
	default:
		return errors.New("unexpected request")
	}
	return nil
}

func TestDeliver(t *testing.T) {
	size := int64(23<<20 + 12345)
	if os.Getenv("BFNET_BIG") != "" {
		size = 386e6 // как то самое видео
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "с наступившим [x].mp4")
	w, _ := os.Create(src)
	want := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(w, want), rand.NewChaCha8([32]byte{1}), size); err != nil {
		t.Fatal(err)
	}
	w.Close()
	thumb := filepath.Join(dir, "t.jpg")
	os.WriteFile(thumb, []byte("jpg"), 0o600)
	out, _ := os.Create(filepath.Join(dir, "out"))
	defer out.Close()
	f := &fakeTG{out: out, parts: map[int]bool{}}
	api := tg.NewClient(f)
	var mu sync.Mutex
	var top int64
	id, err := deliver(context.Background(), api, uploader.NewUploader(api).WithThreads(8), 5,
		File{Path: src, Kind: "video", Thumb: thumb, Duration: 90, Width: 1920, Height: 1080, Caption: "привет"},
		[][]Button{{{"🎵 MP3", "cv:mp3"}}}, func(done, total int64) {
			mu.Lock()
			top = max(top, done)
			mu.Unlock()
			if total != size {
				t.Errorf("total %d", total)
			}
		})
	if err != nil || id != 77 {
		t.Fatalf("%d %v", id, err)
	}
	if top != size || len(f.parts) != f.total {
		t.Errorf("progress %d of %d, parts %d of %d", top, size, len(f.parts), f.total)
	}
	got := sha256.New()
	out.Seek(0, 0)
	io.Copy(got, out)
	if !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Error("the file arrived different")
	}
	m := f.sent.Media.(*tg.InputMediaUploadedDocument)
	if m.MimeType != "video/mp4" || m.ForceFile || m.Thumb == nil || len(m.Attributes) != 2 || f.sent.Message != "привет" {
		t.Errorf("message: %+v", m)
	}
	kb := f.sent.ReplyMarkup.(*tg.ReplyInlineMarkup)
	if d := kb.Rows[0].Buttons[0].Type.(*tg.InlineButtonTypeCallback).Data; string(d) != "cv:mp3" {
		t.Errorf("button: %q", d)
	}
}

func TestCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(config.AppKey{ID: 1, Hash: "x"}, "1:x", t.TempDir()).Send(ctx, 5, File{}, nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// BFNET_NET=1: настоящий Telegram, выдуманный ключ. Должен ответить, что ключа не знает.
func TestWrongKeyLive(t *testing.T) {
	if os.Getenv("BFNET_NET") == "" {
		t.Skip("needs the internet")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	k, _ := config.ParseAppKey("2", "00000000000000000000000000000000")
	if err := Check(ctx, k, "123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"); !errors.Is(err, ErrKey) {
		t.Fatalf("got %v", err)
	}
}
