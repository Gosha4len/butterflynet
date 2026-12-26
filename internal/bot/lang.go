package bot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync/atomic"
)

// Язык у каждого человека свой и едет вместе с сообщением в ctx (withLang в handle).
// langEN - язык хозяина: для всего, что бот делает сам, без сообщения.
var langEN atomic.Bool

type langKey struct{}

func SetLang(l string) { langEN.Store(l == "en") }

func Lang() string {
	if langEN.Load() {
		return "en"
	}
	return "ru"
}

func withLang(ctx context.Context, l string) context.Context {
	return context.WithValue(ctx, langKey{}, l)
}

func langOf(ctx context.Context) string {
	if l, ok := ctx.Value(langKey{}).(string); ok {
		return l
	}
	return Lang()
}

// T picks the text for the person this ctx belongs to.
func T(ctx context.Context, ru, en string) string {
	if langOf(ctx) == "en" {
		return en
	}
	return ru
}

// ruCodes: языки Telegram, при которых русский понятнее английского.
var ruCodes = []string{"ru", "be", "kk", "ky", "uz", "tg"}

// guessLang: язык по настройке Telegram у человека; пусто, если Telegram её не сказал.
func guessLang(code string) string {
	code, _, _ = strings.Cut(strings.ToLower(code), "-")
	if code == "" {
		return ""
	}
	for _, c := range ruCodes {
		if c == code {
			return "ru"
		}
	}
	return "en"
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
