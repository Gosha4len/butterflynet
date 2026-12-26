package bot

// Новая версия butterflyNET. Раз в сутки бот смотрит, какой релиз последний на GitHub.
// Если он новее этого, после скачивания хозяин видит уведомление с командой для обновления.
// Кнопка «Понятно» глушит уведомление до следующей версии. Сам бот не обновляется:
// у службы урезанные права и менять свою программу она не может, обновляет установщик.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Gosha4len/butterflynet/internal/tools"
)

// Version - версия этой программы, её ставит main.
var Version = "dev"

const (
	Repo        = "Gosha4len/butterflynet"
	releasePage = "https://github.com/" + Repo + "/releases/latest"
	installSh   = "curl -fsSL https://github.com/" + Repo + "/releases/latest/download/install.sh -o install.sh && sh install.sh"
	installPs   = "irm https://github.com/" + Repo + "/releases/latest/download/install.ps1 -OutFile install.ps1; powershell -ExecutionPolicy Bypass -File .\\install.ps1"
)

type releaseState struct {
	Latest    string `json:"latest"`     // последний релиз на GitHub
	Seen      string `json:"seen"`       // про эту версию хозяин нажал «Понятно»
	CheckedAt int64  `json:"checked_at"` // когда смотрели
}

func (b *Bot) releaseFile() string { return filepath.Join(b.layout.State, "release.json") }

func (b *Bot) loadRelease() {
	data, err := os.ReadFile(b.releaseFile())
	if err != nil {
		return
	}
	b.rmu.Lock()
	defer b.rmu.Unlock()
	json.Unmarshal(data, &b.rel)
}

// saveRelease пишет файл; вызывать под b.rmu.
func (b *Bot) saveRelease() {
	data, _ := json.Marshal(b.rel)
	tmp := b.releaseFile() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("release state: %v", err)
		return
	}
	os.Rename(tmp, b.releaseFile())
}

// checkRelease спрашивает GitHub не чаще раза в 20 часов.
func (b *Bot) checkRelease(ctx context.Context) {
	b.rmu.Lock()
	recent := time.Since(time.Unix(b.rel.CheckedAt, 0)) < 20*time.Hour
	b.rmu.Unlock()
	if recent {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tag, err := tools.LatestTag(ctx, Repo)
	if err != nil {
		log.Printf("release check: %v", err)
		return
	}
	b.rmu.Lock()
	defer b.rmu.Unlock()
	b.rel.Latest, b.rel.CheckedAt = tag, time.Now().Unix()
	b.saveRelease()
}

// parseVer: "v1.2.3" → [1 2 3]; не версия (например "dev") → false.
func parseVer(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		if j := strings.IndexAny(p, "-+"); j >= 0 && i == 2 {
			p = p[:j]
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Newer: a новее b. Если одна из них не версия, то нет.
func Newer(a, b string) bool {
	x, ok1 := parseVer(a)
	y, ok2 := parseVer(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// pendingRelease: про какую версию надо напомнить хозяину ("" - ни про какую).
func (b *Bot) pendingRelease() string {
	b.rmu.Lock()
	defer b.rmu.Unlock()
	if Newer(b.rel.Latest, Version) && b.rel.Seen != b.rel.Latest {
		return b.rel.Latest
	}
	return ""
}

func releaseText(ctx context.Context, tag string) string {
	cmd, where := installSh, T(ctx, "в терминале", "in the terminal")
	if runtime.GOOS == "windows" {
		cmd, where = installPs, T(ctx, "в PowerShell от имени администратора", "in PowerShell as administrator")
	}
	return fmt.Sprintf(T(ctx,
		"🦋 Вышла новая версия butterflyNET <b>%s</b> (у тебя %s).\n\n"+
			"Чтобы обновить, на компьютере с ботом запусти %s:\n<code>%s</code>\n"+
			"и выбери «Обновить». Токен, люди и настройки останутся.",
		"🦋 butterflyNET <b>%s</b> is out (you have %s).\n\n"+
			"To update, on the computer with the bot run %s:\n<code>%s</code>\n"+
			"and choose Update. The token, people and settings stay."),
		escape(tag), escape(Version), where, escape(cmd))
}

// noticeRelease: после скачивания у хозяина, если вышла версия, про которую он ещё не нажал «Понятно».
func (b *Bot) noticeRelease(ctx context.Context, chat int64) {
	if !b.isOwner(chat) { // в личке с ботом номер чата = номер человека
		return
	}
	tag := b.pendingRelease()
	if tag == "" {
		return
	}
	kb := &Keyboard{Rows: [][]Button{{
		btn(T(ctx, "👌 Понятно", "👌 Got it"), "rel:"+tag),
		{Text: T(ctx, "📄 Что нового", "📄 What's new"), URL: releasePage},
	}}}
	b.tg.Send(ctx, chat, releaseText(ctx, tag), 0, kb)
}

// releaseButton: «Понятно» - больше не напоминать про эту версию.
func (b *Bot) releaseButton(ctx context.Context, cq *CallbackQuery, tag string) {
	if !b.isOwner(cq.From.ID) {
		b.tg.Answer(ctx, cq.ID, "", false)
		return
	}
	b.rmu.Lock()
	b.rel.Seen = tag
	b.saveRelease()
	b.rmu.Unlock()
	b.tg.Answer(ctx, cq.ID, fmt.Sprintf(T(ctx, "Больше не напомню про %s", "I will not remind about %s again"), tag), false)
	b.tg.Edit(ctx, cq.Message.Chat.ID, cq.Message.MessageID, releaseText(ctx, tag), nil)
}
