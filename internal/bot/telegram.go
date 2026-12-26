package bot

// Мини-клиент Telegram Bot API на стандартной библиотеке: long polling, сообщения, кнопки, загрузка файлов.
// Файлы отправляются потоком (без чтения целиком в память) с заранее посчитанной длиной тела.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type User struct {
	ID           int64  `json:"id"`
	LanguageCode string `json:"language_code"`
	FirstName    string `json:"first_name"`
	Username     string `json:"username"`
}

type Chat struct {
	ID int64 `json:"id"`
}

type PhotoSize struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	FileSize int64  `json:"file_size"`
}

// TGFile - аудио, видео или документ в сообщении: то, что нужно, чтобы забрать его и подписать.
type TGFile struct {
	FileID    string `json:"file_id"`
	FileSize  int64  `json:"file_size"`
	Duration  int    `json:"duration"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	FileName  string `json:"file_name"`
	MimeType  string `json:"mime_type"`
	Title     string `json:"title"`
	Performer string `json:"performer"`

	chat, msg int64 // сообщение бота с этим файлом: по нему ищем свою копию
}

type SharedUser struct {
	UserID    int64  `json:"user_id"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type UsersShared struct {
	RequestID int          `json:"request_id"`
	Users     []SharedUser `json:"users"`
}

type Message struct {
	MessageID   int64        `json:"message_id"`
	From        *User        `json:"from"`
	Chat        Chat         `json:"chat"`
	Text        string       `json:"text"`
	Caption     string       `json:"caption"`
	Photo       []PhotoSize  `json:"photo"`
	Audio       *TGFile      `json:"audio"`
	Video       *TGFile      `json:"video"`
	Voice       *TGFile      `json:"voice"`
	VideoNote   *TGFile      `json:"video_note"`
	Animation   *TGFile      `json:"animation"`
	Document    *TGFile      `json:"document"`
	ReplyTo     *Message     `json:"reply_to_message"`
	Markup      *Keyboard    `json:"reply_markup"`
	UsersShared *UsersShared `json:"users_shared"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data,omitempty"`
	URL  string `json:"url,omitempty"` // a link button instead of a callback
}

type Keyboard struct {
	Rows [][]Button `json:"inline_keyboard"`
}

type APIError struct {
	Code       int
	Desc       string
	RetryAfter int
}

func (e *APIError) Error() string { return fmt.Sprintf("telegram %d: %s", e.Code, e.Desc) }

func isTooLarge(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && (ae.Code == 413 || strings.Contains(strings.ToLower(ae.Desc), "too large"))
}

func isNotModified(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && strings.Contains(ae.Desc, "not modified")
}

type TG struct {
	base   string // https://api.telegram.org/bot<token>
	files  string // https://api.telegram.org/file/bot<token>
	poll   *http.Client
	upload *http.Client
}

func NewTG(apiURL, token string) *TG {
	return &TG{
		base:   strings.TrimRight(apiURL, "/") + "/bot" + token,
		files:  strings.TrimRight(apiURL, "/") + "/file/bot" + token,
		poll:   &http.Client{Timeout: 75 * time.Second},
		upload: &http.Client{Timeout: 60 * time.Minute},
	}
}

type apiResp struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	ErrorCode   int             `json:"error_code"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// hideURL убирает адрес (в нём токен) из сетевых ошибок, чтобы токен не попал в журнал.
func hideURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

func (t *TG) do(ctx context.Context, cl *http.Client, method, ctype string, body func() (io.Reader, int64, error), out any) error {
	for attempt := 0; ; attempt++ {
		r, n, err := body()
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/"+method, r)
		if err != nil {
			return hideURL(err)
		}
		req.Header.Set("Content-Type", ctype)
		req.ContentLength = n
		resp, err := cl.Do(req)
		if c, ok := r.(io.Closer); ok {
			c.Close()
		}
		if err != nil {
			return hideURL(err)
		}
		var ar apiResp
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&ar)
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("%s: answer is not JSON (HTTP %d)", method, resp.StatusCode)
		}
		if ar.OK {
			if out != nil {
				return json.Unmarshal(ar.Result, out)
			}
			return nil
		}
		ae := &APIError{Code: ar.ErrorCode, Desc: ar.Description, RetryAfter: ar.Parameters.RetryAfter}
		if ae.Code == 429 && ae.RetryAfter > 0 && attempt < 3 {
			select {
			case <-time.After(time.Duration(ae.RetryAfter) * time.Second):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return ae
	}
}

func (t *TG) Call(ctx context.Context, method string, params any, out any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	cl := http.DefaultClient
	if method == "getUpdates" {
		cl = t.poll
	} else {
		cl = &http.Client{Timeout: 60 * time.Second}
	}
	return t.do(ctx, cl, method, "application/json", func() (io.Reader, int64, error) {
		return bytes.NewReader(data), int64(len(data)), nil
	}, out)
}

// FilePart - файл для multipart; Field - имя поля (video, audio, thumbnail, attach-имя).
type FilePart struct {
	Field string
	Path  string
}

// multiReadCloser - тело запроса из кусков; закрывает открытые файлы.
type multiReadCloser struct {
	io.Reader
	files []*os.File
}

func (m *multiReadCloser) Close() error {
	for _, f := range m.files {
		f.Close()
	}
	return nil
}

func quoteName(s string) string {
	r := strings.NewReplacer("\\", "\\\\", `"`, `\"`, "\r", " ", "\n", " ")
	return r.Replace(s)
}

// buildMultipart собирает тело multipart/form-data потоком и считает его длину заранее.
func buildMultipart(boundary string, fields map[string]string, files []FilePart) (io.Reader, int64, error) {
	var readers []io.Reader
	var opened []*os.File
	var total int64
	add := func(s string) {
		readers = append(readers, strings.NewReader(s))
		total += int64(len(s))
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		add("--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + quoteName(k) + "\"\r\n\r\n" + fields[k] + "\r\n")
	}
	for _, fp := range files {
		f, err := os.Open(fp.Path)
		if err != nil {
			for _, o := range opened {
				o.Close()
			}
			return nil, 0, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, 0, err
		}
		opened = append(opened, f)
		add("--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + quoteName(fp.Field) +
			"\"; filename=\"" + quoteName(filepath.Base(fp.Path)) + "\"\r\nContent-Type: application/octet-stream\r\n\r\n")
		readers = append(readers, f)
		total += st.Size()
		add("\r\n")
	}
	add("--" + boundary + "--\r\n")
	return &multiReadCloser{io.MultiReader(readers...), opened}, total, nil
}

func (t *TG) Upload(ctx context.Context, method string, fields map[string]string, files []FilePart, out any) error {
	var rb [16]byte
	if _, err := rand.Read(rb[:]); err != nil {
		return err
	}
	boundary := "butterflynet" + hex.EncodeToString(rb[:])
	return t.do(ctx, t.upload, method, "multipart/form-data; boundary="+boundary,
		func() (io.Reader, int64, error) { return buildMultipart(boundary, fields, files) }, out)
}

// ---------- удобные обёртки ----------

func (t *TG) Send(ctx context.Context, chat int64, text string, replyTo int64, kb *Keyboard) (int64, error) {
	p := map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true}}
	if replyTo != 0 {
		p["reply_parameters"] = map[string]any{"message_id": replyTo, "allow_sending_without_reply": true}
	}
	if kb != nil {
		p["reply_markup"] = kb
	}
	var m Message
	err := t.Call(ctx, "sendMessage", p, &m)
	return m.MessageID, err
}

func (t *TG) Edit(ctx context.Context, chat, msg int64, text string, kb *Keyboard) error {
	p := map[string]any{"chat_id": chat, "message_id": msg, "text": text, "parse_mode": "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true}}
	if kb != nil {
		p["reply_markup"] = kb
	}
	err := t.Call(ctx, "editMessageText", p, nil)
	if isNotModified(err) {
		return nil
	}
	return err
}

func (t *TG) Delete(ctx context.Context, chat, msg int64) error {
	return t.Call(ctx, "deleteMessage", map[string]any{"chat_id": chat, "message_id": msg}, nil)
}

func (t *TG) Answer(ctx context.Context, id, text string, alert bool) error {
	return t.Call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text, "show_alert": alert}, nil)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// GetFile downloads a file the user sent (up to max bytes) into memory.
func (t *TG) GetFile(ctx context.Context, fileID string, max int64) ([]byte, error) {
	var f struct {
		FilePath string `json:"file_path"`
	}
	if err := t.Call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return nil, err
	}
	if f.FilePath == "" || strings.Contains(f.FilePath, "..") {
		return nil, errors.New("getFile: no file path")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", t.files+"/"+f.FilePath, nil)
	if err != nil {
		return nil, hideURL(err)
	}
	resp, err := t.poll.Do(req)
	if err != nil {
		return nil, hideURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("getFile: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, hideURL(err)
	}
	if int64(len(data)) > max {
		return nil, errors.New("getFile: file is too large")
	}
	return data, nil
}
