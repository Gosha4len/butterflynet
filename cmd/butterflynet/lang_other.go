//go:build !windows

package main

import (
	"os/exec"
	"runtime"
	"strings"
)

// osLang: a terminal of macOS can be told not to pass the language on; then the system itself is asked.
func osLang() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return ""
	}
	return firstTag(string(out))
}

// firstTag reads ( "ru-KR", "ko-KR" ), one to a line.
func firstTag(list string) string {
	for _, l := range strings.Split(list, "\n") {
		if l = strings.Trim(l, " \t\",()"); l != "" {
			return l
		}
	}
	return ""
}
