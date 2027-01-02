// Package whole отправляет файл до 2000 МБ одним куском. Обычный способ для ботов (Bot API) берёт до 50 МБ,
// а по протоколу самого Telegram (MTProto) боту можно столько же, сколько человеку. Для этого нужен ключ
// приложения с my.telegram.org. Писем и чатов этот вход не читает: только отдаёт файл.
package whole

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/message/unpack"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// Max: 4000 кусков по 512 КБ, https://core.telegram.org/api/config (upload_max_fileparts_default).
const Max = 4000 * 512 << 10

var (
	connectWait = 40 * time.Second // не вошли за это время - шлём по-старому
	stallWait   = 2 * time.Minute  // столько без единого нового куска - связь умерла
)

var (
	ErrKey     = errors.New("Telegram does not know this app key")
	ErrConnect = errors.New("no connection to Telegram")
	ErrStall   = errors.New("the upload got stuck")
)

type File struct {
	Path, Kind       string // Kind: video | audio | file
	Title, Performer string
	Caption, Thumb   string
	Duration         int
	Width, Height    int
}

type Button struct{ Text, Data string }

type Sender struct {
	key   config.AppKey
	token string
	dir   string // где лежит вход, чтобы не входить на каждый файл
	mu    sync.Mutex
}

func New(key config.AppKey, token, dir string) *Sender {
	return &Sender{key: key, token: token, dir: dir}
}

// Send отдаёт файл в личный чат и возвращает номер сообщения. Файлы идут по одному.
func (s *Sender) Send(ctx context.Context, user int64, f File, kb [][]Button, progress func(done, total int64)) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	id, _, _ := strings.Cut(s.token, ":")
	store := &session.FileStorage{Path: filepath.Join(s.dir, "whole-"+id+".session")}
	var msg int64
	err := connect(ctx, s.key, s.token, store, func(ctx context.Context, c *telegram.Client, alive func()) (err error) {
		msg, err = deliver(ctx, c.API(), c.Uploader(), user, f, kb, func(done, total int64) {
			alive()
			if progress != nil {
				progress(done, total)
			}
		})
		return err
	})
	return msg, err
}

// Check входит с этим ключом один раз и ничего не сохраняет.
func Check(ctx context.Context, key config.AppKey, token string) error {
	return connect(ctx, key, token, &session.StorageMemory{}, func(context.Context, *telegram.Client, func()) error { return nil })
}

// connect держит связь, пока работает do. alive отодвигает срок, после которого связь считается мёртвой.
func connect(ctx context.Context, key config.AppKey, token string, store session.Storage, do func(ctx context.Context, c *telegram.Client, alive func()) error) error {
	run, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var in atomic.Bool
	watch := time.AfterFunc(connectWait, func() {
		if in.Load() {
			cancel(ErrStall)
		} else {
			cancel(ErrConnect)
		}
	})
	defer watch.Stop()
	alive := func() { watch.Reset(stallWait) }
	c := telegram.NewClient(key.ID, key.Hash, telegram.Options{SessionStorage: store, NoUpdates: true,
		Device: telegram.DeviceConfig{DeviceModel: "butterflyNET", SystemVersion: "bot", AppVersion: "1"}})
	err := c.Run(run, func(ctx context.Context) error {
		st, err := c.Auth().Status(ctx)
		if err != nil {
			return err
		}
		if !st.Authorized {
			if _, err := c.Auth().Bot(ctx, token); err != nil {
				return err
			}
		}
		in.Store(true) // вошли: дальше следим уже за отправкой
		alive()
		return do(ctx, c, alive)
	})
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err == nil:
		return nil
	case tgerr.Is(err, "API_ID_INVALID", "API_ID_PUBLISHED_FLOOD"):
		return ErrKey
	}
	if why := context.Cause(run); errors.Is(why, ErrConnect) || errors.Is(why, ErrStall) {
		return why
	}
	return err
}

type chunks func(done, total int64)

func (c chunks) Chunk(_ context.Context, st uploader.ProgressState) error {
	c(st.Uploaded, st.Total)
	return nil
}

func deliver(ctx context.Context, api *tg.Client, up *uploader.Uploader, user int64, f File, kb [][]Button, progress func(done, total int64)) (int64, error) {
	var thumb tg.InputFileClass
	if f.Thumb != "" { // без обложки файл всё равно дойдёт
		thumb, _ = up.FromPath(ctx, f.Thumb)
	}
	file, err := up.WithProgress(chunks(progress)).FromPath(ctx, f.Path)
	if err != nil {
		return 0, fmt.Errorf("upload: %w", err)
	}
	name := filepath.Base(f.Path)
	media := &tg.InputMediaUploadedDocument{File: file, MimeType: mimeOf(name), ForceFile: f.Kind == "file",
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: name}}}
	if thumb != nil {
		media.SetThumb(thumb)
	}
	switch f.Kind {
	case "video":
		media.Attributes = append(media.Attributes, &tg.DocumentAttributeVideo{SupportsStreaming: true,
			Duration: float64(f.Duration), W: f.Width, H: f.Height})
	case "audio":
		a := &tg.DocumentAttributeAudio{Duration: f.Duration}
		if f.Title != "" {
			a.SetTitle(f.Title)
		}
		if f.Performer != "" {
			a.SetPerformer(f.Performer)
		}
		media.Attributes = append(media.Attributes, a)
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return 0, err
	}
	// access_hash 0 - так боты обращаются к тем, кто им уже писал: https://core.telegram.org/api/peers
	req := &tg.MessagesSendMediaRequest{Peer: &tg.InputPeerUser{UserID: user}, Media: media, Message: f.Caption,
		RandomID: int64(binary.LittleEndian.Uint64(rnd[:]))}
	if m := markup(kb); m != nil {
		req.SetReplyMarkup(m)
	}
	id, err := unpack.MessageID(api.MessagesSendMedia(ctx, req))
	if err != nil {
		return 0, fmt.Errorf("send: %w", err)
	}
	return int64(id), nil
}

func markup(kb [][]Button) tg.ReplyMarkupClass {
	m := &tg.ReplyInlineMarkup{}
	for _, row := range kb {
		var r tg.KeyboardInlineButtonRow
		for _, b := range row {
			r.Buttons = append(r.Buttons, tg.KeyboardInlineButton{Text: b.Text, Type: &tg.InlineButtonTypeCallback{Data: []byte(b.Data)}})
		}
		m.Rows = append(m.Rows, r)
	}
	if len(m.Rows) == 0 {
		return nil
	}
	return m
}

func mimeOf(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	}
	return "application/octet-stream"
}

// Forget убирает сохранённый вход: после нового ключа входим заново.
func Forget(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, "whole-*.session"))
	for _, p := range old {
		os.Remove(p)
	}
}
