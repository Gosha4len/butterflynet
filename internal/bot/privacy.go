package bot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
			"<b>Как удалить</b>\nПопроси хозяина бота: он убирает тебя из списка, и вместе с этим удаляются номер, подпись, язык и файлы. Переписку удали в самом Telegram.\n\n"+
			"Бот работает через Telegram API, но сделан не Telegram и с ним не связан.",
			"• The error log: if a download failed, its link may stay there.\n\nThere is no download history. No ads, the data is not sold and not used to train AI.\n\n"+
				"<b>Where a request goes</b>\nThe sites I download from see the link or the name. Files go through Telegram.\n\n"+
				"<b>How to delete it</b>\nAsk the bot owner: when they remove you from the list, your ID, note, language and files go too. Delete the chat in Telegram itself.\n\n"+
				"The bot uses the Telegram API, but it is not made by Telegram or connected with it.")
}

// dropKept удаляет большие файлы, которые хранились для этого человека.
func (b *Bot) dropKept(user int64) {
	files, _ := filepath.Glob(filepath.Join(b.keepDir(), fmt.Sprintf("%d_*", user)))
	for _, p := range files {
		os.Remove(p)
	}
}
