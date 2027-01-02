package main

import "golang.org/x/sys/windows"

// osLang: Windows keeps the language in the settings of the person, not in the environment.
func osLang() string {
	tags, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(tags) == 0 {
		return ""
	}
	return tags[0]
}
