// Package setup talks to Telegram during installation: checks the token, finds out the owner's
// Telegram ID by itself (the owner just sends /start to the new bot) and fills the bot profile.
package setup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Gosha4len/butterflynet/internal/bot"
)

// BotFather is where every Telegram bot is made.
const BotFather = "https://t.me/BotFather"

type BotInfo struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
	IsBot     bool   `json:"is_bot"`
}

type Person struct {
	ID        int64
	FirstName string
	Username  string
	Chat      int64
}

func tg(token string) *bot.TG { return bot.NewTG(bot.DefaultAPI, token) }

// CheckToken asks Telegram who this token belongs to.
func CheckToken(ctx context.Context, token string) (*BotInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var me BotInfo
	if err := tg(token).Call(ctx, "getMe", nil, &me); err != nil {
		var ae *bot.APIError
		if errors.As(err, &ae) && (ae.Code == 401 || ae.Code == 404) {
			return nil, errors.New("bad token")
		}
		return nil, err
	}
	if !me.IsBot {
		return nil, errors.New("bad token")
	}
	return &me, nil
}

type update struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string `json:"text"`
		From *struct {
			ID        int64  `json:"id"`
			IsBot     bool   `json:"is_bot"`
			FirstName string `json:"first_name"`
			Username  string `json:"username"`
		} `json:"from"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
	} `json:"message"`
}

// WaitForStart waits until somebody sends /start to the bot in a private chat and returns that person.
// Old messages are skipped, so only a /start sent after the installer asked counts.
func WaitForStart(ctx context.Context, token string) (*Person, error) {
	t := tg(token)
	t.Call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": true}, nil)
	var offset int64
	var old []update
	if err := t.Call(ctx, "getUpdates", map[string]any{"offset": -1, "timeout": 0}, &old); err == nil && len(old) > 0 {
		offset = old[len(old)-1].UpdateID + 1
	}
	for ctx.Err() == nil {
		var ups []update
		err := t.Call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message"}}, &ups)
		if err != nil {
			var ae *bot.APIError
			if errors.As(err, &ae) && ae.Code == 409 {
				return nil, errors.New("this bot is already running somewhere else (another copy of butterflyNET or another program uses the same token). Stop it, or make a new token in @BotFather")
			}
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, u := range ups {
			offset = u.UpdateID + 1
			m := u.Message
			if m == nil || m.From == nil || m.From.IsBot || m.Chat.Type != "private" {
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(m.Text), "/start") {
				// confirm the offset so this /start does not reach the bot later
				t.Call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 0}, nil)
				return &Person{ID: m.From.ID, FirstName: m.From.FirstName, Username: m.From.Username, Chat: m.Chat.ID}, nil
			}
		}
	}
	return nil, ctx.Err()
}

// Say sends a plain message from the bot (used to say hello during setup).
func Say(ctx context.Context, token string, chat int64, text string) {
	tg(token).Call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": text}, nil)
}

// Profile fills the name and the descriptions Telegram shows. Empty fields are left as they are.
func Profile(ctx context.Context, token, name, about, lang string) error {
	t := tg(token)
	if name != "" {
		if err := t.Call(ctx, "setMyName", map[string]any{"name": name}, nil); err != nil {
			return fmt.Errorf("name: %w", err)
		}
	}
	if about == "" {
		about = DefaultAbout(lang)
	}
	if err := t.Call(ctx, "setMyShortDescription", map[string]any{"short_description": about}, nil); err != nil {
		return fmt.Errorf("description: %w", err)
	}
	if err := t.Call(ctx, "setMyDescription", map[string]any{"description": DefaultIntro(lang)}, nil); err != nil {
		return err
	}
	// тем, у кого Telegram на другом языке, описание на нём
	other := "en"
	if lang == "en" {
		other = "ru"
	}
	if err := t.Call(ctx, "setMyShortDescription", map[string]any{"short_description": DefaultAbout(other), "language_code": other}, nil); err != nil {
		return err
	}
	return t.Call(ctx, "setMyDescription", map[string]any{"description": DefaultIntro(other), "language_code": other}, nil)
}

func DefaultAbout(lang string) string {
	if lang == "en" {
		return "My downloader: YouTube, Instagram, TikTok, VK, Twitch, X, Pinterest, SoundCloud, Spotify and more."
	}
	return "Моя качалка: YouTube, Instagram, TikTok, VK, Twitch, X, SoundCloud, Spotify, Яндекс Музыка и другие."
}

// DefaultIntro is shown in an empty chat with the bot, before Start.
func DefaultIntro(lang string) string {
	if lang == "en" {
		return "A personal downloader on my own computer.\nSend a link, pick the quality, get the file.\nFor personal use and testing only : )"
	}
	return "Личная качалка на моём компьютере.\nКидай ссылку, выбирай качество, получай файл.\nТолько для личного использования и тестирования : )"
}
