package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

func (b *Bot) sendItems(ctx context.Context, chat int64, items []Item) ([]string, error) {
	var skipped []string
	var ok []Item
	for _, it := range items {
		if sz := fileSize(it.Path); sz > b.cfg.Limit {
			skipped = append(skipped, fmt.Sprintf(T(ctx, "%s: %.0f МБ, а Telegram пускает до %d МБ. Выбери качество ниже.", "%s: %.0f MB, but Telegram allows up to %d MB. Pick a lower quality."),
				truncRunes(filepath.Base(it.Path), 60), float64(sz)/1e6, b.cfg.Limit>>20))
		} else {
			ok = append(ok, it)
		}
	}
	var visual, rest []Item
	for _, it := range ok {
		if it.Kind == "photo" || it.Kind == "video" {
			visual = append(visual, it)
		} else {
			rest = append(rest, it)
		}
	}
	if len(visual) > 1 { // a carousel goes as albums of 10
		for i := 0; i < len(visual); i += 10 {
			if err := b.sendGroup(ctx, chat, visual[i:min(i+10, len(visual))]); err != nil {
				if isTooLarge(err) {
					skipped = append(skipped, T(ctx, "Альбом не влез в лимит Telegram.", "The album does not fit the Telegram limit."))
					continue
				}
				return skipped, err
			}
		}
	} else {
		rest = append(visual, rest...)
	}
	var docs, other []Item
	for _, it := range rest {
		if it.Kind == "file" {
			docs = append(docs, it)
		} else {
			other = append(other, it)
		}
	}
	if len(docs) > 1 { // файлы-оригиналы тоже альбомом, по 10
		for i := 0; i < len(docs); i += 10 {
			if err := b.sendGroup(ctx, chat, docs[i:min(i+10, len(docs))]); err != nil {
				if isTooLarge(err) {
					skipped = append(skipped, T(ctx, "Альбом не влез в лимит Telegram.", "The album does not fit the Telegram limit."))
					continue
				}
				return skipped, err
			}
		}
		rest = other
	}
	for _, it := range rest {
		if err := b.sendOne(ctx, chat, it); err != nil {
			if isTooLarge(err) {
				skipped = append(skipped, truncRunes(filepath.Base(it.Path), 60)+T(ctx, ": Telegram не принял, слишком большой.", ": Telegram refused it, too large."))
				continue
			}
			return skipped, err
		}
	}
	return skipped, nil
}

func (b *Bot) sendOne(ctx context.Context, chat int64, it Item) error {
	f := map[string]string{"chat_id": itoa(chat)}
	if it.Caption != "" {
		f["caption"] = truncRunes(it.Caption, 1000)
	}
	files := []FilePart{}
	setDims := func() {
		if it.Duration > 0 {
			f["duration"] = strconv.Itoa(it.Duration)
		}
		if it.Width > 0 && it.Height > 0 {
			f["width"], f["height"] = strconv.Itoa(it.Width), strconv.Itoa(it.Height)
		}
	}
	thumb := func() {
		if it.Thumb != "" {
			files = append(files, FilePart{"thumbnail", it.Thumb})
		}
	}
	var method string
	switch {
	case it.Kind == "video":
		method = "sendVideo"
		f["supports_streaming"] = "true"
		setDims()
		files = append(files, FilePart{"video", it.Path})
		thumb()
	case it.Kind == "audio":
		method = "sendAudio"
		if it.Title != "" {
			f["title"] = truncRunes(it.Title, 64)
		}
		if it.Performer != "" {
			f["performer"] = truncRunes(it.Performer, 64)
		}
		if it.Duration > 0 {
			f["duration"] = strconv.Itoa(it.Duration)
		}
		files = append(files, FilePart{"audio", it.Path})
		thumb()
	case it.Kind == "photo" && fileSize(it.Path) < 10<<20:
		method = "sendPhoto"
		files = append(files, FilePart{"photo", it.Path})
	default:
		method = "sendDocument"
		files = append(files, FilePart{"document", it.Path})
		thumb()
	}
	if kb := b.sentKB(ctx, it); kb != nil && method != "sendDocument" {
		if kj, err := json.Marshal(kb); err == nil {
			f["reply_markup"] = string(kj)
		}
	}
	var sent Message
	if err := b.tg.Upload(ctx, method, f, files, &sent); err != nil {
		return err
	}
	if method == "sendVideo" || method == "sendAudio" {
		b.keep(chat, sent.MessageID, it.Path)
	}
	return nil
}

func (b *Bot) sendGroup(ctx context.Context, chat int64, items []Item) error {
	var media []map[string]any
	var files []FilePart
	for i, it := range items {
		name := fmt.Sprintf("f%d", i)
		m := map[string]any{"type": "photo", "media": "attach://" + name}
		if it.Kind == "file" {
			m["type"] = "document"
		}
		if it.Kind == "video" {
			m["type"] = "video"
			m["supports_streaming"] = true
			if it.Width > 0 && it.Height > 0 {
				m["width"], m["height"] = it.Width, it.Height
			}
			if it.Duration > 0 {
				m["duration"] = it.Duration
			}
		}
		media = append(media, m)
		files = append(files, FilePart{name, it.Path})
	}
	mj, err := json.Marshal(media)
	if err != nil {
		return err
	}
	return b.tg.Upload(ctx, "sendMediaGroup", map[string]string{"chat_id": itoa(chat), "media": string(mj)}, files, nil)
}
