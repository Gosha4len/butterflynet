package bot

import (
	"crypto/rand"
	"encoding/hex"
	"sync/atomic"
)

// The bot speaks one language at a time (the owner picks it in /settings).
var langEN atomic.Bool

func SetLang(l string) { langEN.Store(l == "en") }

func Lang() string {
	if langEN.Load() {
		return "en"
	}
	return "ru"
}

// T picks the text for the current language.
func T(ru, en string) string {
	if langEN.Load() {
		return en
	}
	return ru
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
