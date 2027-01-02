package main

import (
	"os"
	"strings"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// pickLang is the language of the intro and the first window when --lang was not
// given: the one asked for with BUTTERFLYNET_LANG, the one chosen when the bot was
// installed, the one of the system. Everybody else gets English.
func pickLang() string {
	if v := os.Getenv("BUTTERFLYNET_LANG"); v != "" {
		return known(v)
	}
	if l, err := config.Detect(); err == nil {
		if s, err := config.LoadSettings(l.SettingsFile()); err == nil {
			return s.Lang
		}
	}
	return systemLang()
}

func systemLang() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := os.Getenv(k)
		if name, _, _ := strings.Cut(v, "."); name == "" || name == "C" || name == "POSIX" {
			continue // says nothing about the language
		}
		return known(v)
	}
	return known(osLang())
}

// known turns "ru_RU.UTF-8", "ru-KR" or "ko-KR" into a language the program speaks.
func known(tag string) string {
	tag = strings.ToLower(tag)
	if i := strings.IndexAny(tag, "-_.@"); i >= 0 {
		tag = tag[:i]
	}
	if tag == "ru" {
		return "ru"
	}
	return "en"
}
