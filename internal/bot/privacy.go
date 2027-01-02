package bot

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Gosha4len/butterflynet/internal/config"
)

// privacyText: что бот хранит. Правила Telegram для ботов требуют, чтобы это мог прочесть каждый пользователь:
// https://telegram.org/tos/bot-developers. Меняешь, что хранится, - меняй и этот текст, и README.
func (b *Bot) privacyText(ctx context.Context) string {
	files := T(ctx, "• Файлы: удаляю сразу после отправки.\n", "• Files: deleted right after sending.\n")
	if h := int(b.keepFor().Hours()); h > 0 {
		files = fmt.Sprintf(T(ctx, "• Файлы: удаляю после отправки. Большие храню до %d ч, чтобы работали кнопки под ними.\n",
			"• Files: deleted after sending. Big ones are kept for up to %d h, so that the buttons under them work.\n"), h)
	}
	return T(ctx, "🔒 <b>Твои данные</b>\n\nБот работает на компьютере хозяина. У автора программы нет сервера, и к нему ничего не уходит.\n\n<b>Что хранится</b>\n"+
		"• Твой номер в Telegram, подпись от хозяина, срок доступа и приглашение: чтобы знать, кого пускать.\n"+
		"• Язык, если ты его выбрал.\n",
		"🔒 <b>Your data</b>\n\nThe bot runs on its owner's computer. The author of the program has no server and receives nothing.\n\n<b>What is kept</b>\n"+
			"• Your Telegram ID, the owner's note, the access period and the invite: to know who may come in.\n"+
			"• Your language, if you chose one.\n") + files +
		T(ctx, "• Журнал ошибок: если что-то не скачалось, в нём может остаться ссылка.\n\nИстории скачиваний нет. Рекламы нет, данные не продаются и не идут на обучение ИИ.\n\n"+
			"<b>Куда уходит запрос</b>\nСсылку или название видят сайты, с которых я качаю. Файлы идут через Telegram.\n\n"+
			"<b>Как удалить</b>\nКнопкой ниже или командой /forget. Переписку удали в самом Telegram.\n\n"+
			"Бот работает через Telegram API, но сделан не Telegram и с ним не связан.",
			"• The error log: if a download failed, its link may stay there.\n\nThere is no download history. No ads, the data is not sold and not used to train AI.\n\n"+
				"<b>Where a request goes</b>\nThe sites I download from see the link or the name. Files go through Telegram.\n\n"+
				"<b>How to delete it</b>\nWith the button below or the /forget command. Delete the chat in Telegram itself.\n\n"+
				"The bot uses the Telegram API, but it is not made by Telegram or connected with it.")
}

// Устроено как у магазина: сначала показать, что хранится, потом кнопка, потом «Да, удалить» или «Нет».
// Хозяину об удалении не сообщаем: так решил Гоша для магазина.

// known: о человеке что-то хранится. Такой может посмотреть и удалить своё, даже если срок доступа вышел.
func (b *Bot) known(user int64) bool {
	s := b.snapshot()
	_, in := s.Find(user)
	return in || s.Langs[user] != "" || len(b.keptOf(user)) > 0
}

func (b *Bot) keptOf(user int64) []string {
	files, _ := filepath.Glob(filepath.Join(b.keepDir(), fmt.Sprintf("%d_*", user)))
	return files
}

func (b *Bot) showPrivacy(ctx context.Context, chat, msg, user int64) {
	text := b.privacyText(ctx)
	var kb *Keyboard
	switch {
	case b.isOwner(user):
		text += T(ctx, "\n\nТы хозяин: люди и их данные в /settings, а свои удалишь вместе с программой, через установщик.",
			"\n\nYou are the owner: people and their data are in /settings, and yours go when you remove the program with the installer.")
	case b.known(user):
		text += "\n\n" + b.mine(ctx, user)
		kb = &Keyboard{Rows: [][]Button{{btn(T(ctx, "🗑 Удалить мои данные", "🗑 Delete my data"), "fg:ask")}}}
	default:
		text += T(ctx, "\n\nСейчас о тебе ничего не хранится.", "\n\nNothing is kept about you now.")
	}
	b.show(ctx, chat, msg, text, kb)
}

// mine: что хранится именно об этом человеке.
func (b *Bot) mine(ctx context.Context, user int64) string {
	s := b.snapshot()
	out := T(ctx, "<b>Сейчас о тебе хранится</b>", "<b>Kept about you now</b>") + fmt.Sprintf(T(ctx, "\n• Номер: <code>%d</code>", "\n• ID: <code>%d</code>"), user)
	if p, ok := s.Find(user); ok {
		out += fmt.Sprintf(T(ctx, "\n• Подпись: %s\n• Доступ: %s", "\n• Note: %s\n• Access: %s"), escape(personName(ctx, p)), termName(ctx, p))
	}
	switch s.Langs[user] {
	case "ru":
		out += T(ctx, "\n• Язык: русский", "\n• Language: Russian")
	case "en":
		out += T(ctx, "\n• Язык: английский", "\n• Language: English")
	}
	if n := len(b.keptOf(user)); n > 0 {
		out += fmt.Sprintf(T(ctx, "\n• Больших файлов: %d", "\n• Big files: %d"), n)
	}
	return out
}

func (b *Bot) askForget(ctx context.Context, chat, msg, user int64) {
	if b.isOwner(user) || !b.known(user) { // удалять нечего
		b.showPrivacy(ctx, chat, msg, user)
		return
	}
	s := b.snapshot()
	text := T(ctx, "⚠️ <b>Удалить твои данные?</b>\n\nБот сотрёт твой номер, подпись, язык и файлы, а скачивания остановит. Он больше не узнает тебя, как будто тебя здесь и не было.",
		"⚠️ <b>Delete your data?</b>\n\nThe bot will erase your ID, note, language and files, and stop your downloads. It will not recognise you any more, as if you had never been here.")
	if s.Access != config.AccessAll {
		text += T(ctx, "\n\n<b>Что это значит</b>\n• Доступ к боту пропадёт сразу.\n", "\n\n<b>What this means</b>\n• You lose access to the bot at once.\n")
		if slices.ContainsFunc(s.Invites, func(i config.Invite) bool { return slices.Contains(i.By, user) }) {
			text += T(ctx, "• Твоё приглашение сгорит: ссылка, по которой ты входил, тебя больше не впустит.\n",
				"• Your invite is gone: the link you came in by will not let you in again.\n")
		}
		text += T(ctx, "• Чтобы вернуться, понадобится новое приглашение от хозяина бота.", "• To come back you will need a new invite from the bot owner.")
	}
	text += T(ctx, "\n\nОтменить удаление нельзя. У хозяина в чате с ботом может остаться сообщение о том, что ты входил.",
		"\n\nThis cannot be undone. The message that you came in may stay in the owner's chat with the bot.")
	b.show(ctx, chat, msg, text, &Keyboard{Rows: [][]Button{{btn(T(ctx, "🗑 Да, удалить", "🗑 Yes, delete"), "fg:yes"), btn(T(ctx, "Нет", "No"), "fg:no")}}})
}

func (b *Bot) forget(ctx context.Context, chat, msg, user int64) {
	if b.isOwner(user) {
		return
	}
	b.stopJobs(chat) // иначе файл, который ещё качается, сохранился бы уже после удаления
	b.takeEdit(chat)
	if err := b.change(func(s *config.Settings) { s.RemovePerson(user) }); err != nil {
		log.Printf("forget: %v", err)
		b.show(ctx, chat, msg, T(ctx, "Не получилось удалить. Попробуй ещё раз: /forget", "Could not delete. Try again: /forget"), nil)
		return
	}
	b.dropKept(user)
	b.tg.Call(ctx, "deleteMyCommands", map[string]any{"scope": map[string]any{"type": "chat", "chat_id": chat}}, nil)
	log.Print("a user deleted their data") // без номера
	text := T(ctx, "✅ Готово, твои данные удалены.", "✅ Done, your data is deleted.")
	if !b.can(user) {
		text += T(ctx, " Доступа к боту больше нет.", " You no longer have access to the bot.")
	}
	b.show(ctx, chat, msg, text, nil)
}

// forgetButton: кнопки под /privacy и /forget.
func (b *Bot) forgetButton(ctx context.Context, cq *CallbackQuery) {
	b.tg.Answer(ctx, cq.ID, "", false)
	if cq.Message == nil {
		return
	}
	chat, msg, user := cq.Message.Chat.ID, cq.Message.MessageID, cq.From.ID
	switch cq.Data {
	case "fg:ask":
		b.askForget(ctx, chat, msg, user)
	case "fg:yes":
		b.forget(ctx, chat, msg, user)
	default:
		b.showPrivacy(ctx, chat, msg, user)
	}
}

func (b *Bot) privacyCommand(ctx context.Context, m *Message) bool {
	switch f := strings.Fields(m.Text); {
	case len(f) == 0 || m.Chat.ID != m.From.ID: // личное показываем только в личном чате
		return false
	case f[0] == "/privacy" || f[0] == "/mydata":
		b.showPrivacy(ctx, m.Chat.ID, 0, m.From.ID)
	case f[0] == "/forget":
		b.askForget(ctx, m.Chat.ID, 0, m.From.ID)
	default:
		return false
	}
	return true
}

// show рисует на месте сообщения msg, а если его нет, шлёт новое.
func (b *Bot) show(ctx context.Context, chat, msg int64, text string, kb *Keyboard) {
	if msg != 0 {
		b.tg.Edit(ctx, chat, msg, text, kb)
		return
	}
	b.tg.Send(ctx, chat, text, 0, kb)
}

// stopJobs останавливает все скачивания в этом чате.
func (b *Bot) stopJobs(chat int64) {
	b.jmu.Lock()
	defer b.jmu.Unlock()
	for key, stop := range b.jobs {
		if strings.HasPrefix(key, itoa(chat)+":") {
			stop()
		}
	}
}

// dropKept удаляет большие файлы, которые хранились для этого человека.
func (b *Bot) dropKept(user int64) {
	for _, p := range b.keptOf(user) {
		os.Remove(p)
	}
}
