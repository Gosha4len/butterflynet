package bot

import (
	"context"
	"log"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// langFor: свой выбор человека, для хозяина язык из настроек, иначе язык его Telegram.
func (b *Bot) langFor(u *User) string {
	b.smu.Lock()
	defer b.smu.Unlock()
	if u.ID == b.settings.Owner {
		return b.settings.Lang
	}
	if l := b.settings.Langs[u.ID]; l != "" {
		return l
	}
	if l := guessLang(u.LanguageCode); l != "" {
		return l
	}
	return b.settings.Lang
}

const maxLangs = 5000 // если бот открыт для всех, список не должен расти без конца

// setUserLang запоминает выбор. Язык хозяина это ещё и язык бота по умолчанию.
func (b *Bot) setUserLang(ctx context.Context, user, chat int64, l string) {
	owner := b.isOwner(user)
	if err := b.change(func(s *config.Settings) {
		if owner {
			s.Lang = l
			return
		}
		if s.Langs == nil {
			s.Langs = map[int64]string{}
		}
		if _, ok := s.Langs[user]; ok || len(s.Langs) < maxLangs {
			s.Langs[user] = l
		}
	}); err != nil {
		log.Printf("settings: %v", err)
	}
	if owner {
		SetLang(l)
	}
	b.chatCommands(withLang(ctx, l), chat, owner)
}

func langKB() *Keyboard {
	return &Keyboard{Rows: [][]Button{{btn("Русский", "lng:ru"), btn("English", "lng:en")}}}
}

func commands(ctx context.Context, owner bool) []map[string]string {
	c := []map[string]string{
		{"command": "start", "description": T(ctx, "Как пользоваться", "How to use")},
		{"command": "language", "description": "Язык / Language"},
		{"command": "privacy", "description": T(ctx, "Что бот хранит о тебе", "What the bot keeps about you")},
	}
	if owner {
		c = append(c, map[string]string{"command": "settings", "description": T(ctx, "Настройки бота", "Bot settings")})
	}
	return c
}

func (b *Bot) chatCommands(ctx context.Context, chat int64, owner bool) {
	b.tg.Call(ctx, "setMyCommands", map[string]any{"commands": commands(ctx, owner),
		"scope": map[string]any{"type": "chat", "chat_id": chat}}, nil)
}

// setCommands fills the "/" menu: по-английски для всех, по-русски тем, у кого такой Telegram.
func (b *Bot) setCommands(ctx context.Context) {
	b.tg.Call(ctx, "setMyCommands", map[string]any{"commands": commands(withLang(ctx, "en"), false)}, nil)
	for _, code := range ruCodes {
		b.tg.Call(ctx, "setMyCommands", map[string]any{"commands": commands(withLang(ctx, "ru"), false), "language_code": code}, nil)
	}
	s := b.snapshot()
	b.chatCommands(withLang(ctx, s.Lang), s.Owner, true)
}
