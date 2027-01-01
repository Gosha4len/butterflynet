# butterflyNET

от GHM (Gosha Help Me) · by gosha_4len

Свой Telegram-бот, который качает по ссылке: YouTube, Instagram (рилсы, посты, карусели), TikTok, VK Видео, Twitch, X (Twitter), Pinterest, SoundCloud, Spotify, Apple Music, Deezer, Шазам и Яндекс Музыка. Бот работает на твоём компьютере, а кто им пользуется, решаешь ты.

Сайта нет в списке? Всё равно кидай ссылку: бот качает через [yt-dlp](https://github.com/yt-dlp/yt-dlp/blob/master/supportedsites.md), а он знает больше тысячи сайтов.

Кидаешь ссылку, бот показывает кнопки качества (720p, 1080p, MP3 320, оригинальный звук), выбираешь, получаешь файл.

[English below](#english)

> Только для личного использования и тестирования : )
> Ты сам отвечаешь за то, что и откуда скачиваешь. Соблюдай правила сайтов и авторские права.

## Установка

Нужен Telegram и компьютер, который будет включён, пока ты пользуешься ботом: Linux (подойдёт Raspberry Pi), macOS или Windows.

Версия 0.1: вживую проверена на Linux (Raspberry Pi 5). Для macOS и Windows программа собирается, но живой проверки ещё не было: если что-то не так, напиши в Issues.

**Linux и macOS**, в терминале:

```bash
curl -fsSL https://github.com/Gosha4len/butterflynet/releases/latest/download/install.sh -o install.sh && sh install.sh
```

**Windows**, в PowerShell от имени администратора:

```powershell
irm https://github.com/Gosha4len/butterflynet/releases/latest/download/install.ps1 -OutFile install.ps1; powershell -ExecutionPolicy Bypass -File .\install.ps1
```

Дальше установщик всё объясняет сам:

1. Выбираешь язык.
2. Создаёшь бота в @BotFather по подсказкам на экране и вставляешь токен.
3. Открываешь своего бота и нажимаешь «Старт». Так установщик узнаёт твой Telegram ID, вводить его не нужно.
4. Выбираешь, кто будет пользоваться ботом: только ты, ты и выбранные люди (каждого подписываешь сам: «Мама», «Серёга с работы») или все.
5. Установщик скачивает yt-dlp, deno и ffmpeg с их официальных страниц, сверяет контрольные суммы и ставит бота в автозапуск.

Этой же командой бот обновляют, меняют токен, смотрят диагностику и удаляют.

## Настройки в самом боте

Хозяин пишет боту `/settings` и меняет кнопками:

- имя, описание и аватарку бота;
- язык (русский или английский);
- кто пользуется ботом: только ты, ты и список или все. Людей добавляешь кнопкой из контактов или строкой `123456789 Мама`, у каждого своя подпись, чтобы было видно, кто за каким ID;
- приглашения: «Кто пользуется» → «Пригласить по ссылке». Выбираешь срок доступа (день, неделя, месяц, навсегда), бот даёт карточку со ссылкой, ты её пересылаешь. Там же выбираешь, сколько действует сама ссылка (час, сутки, 3 дня, неделя) и сколько человек по ней войдёт (1, 3, 5, 10). Кто откроет её поздно, увидит, что ссылка уже не действует. Ссылку можно отозвать, а человека убрать или продлить;
- список людей: у каждого свой номер, по десять на странице. Человека можно найти по номеру, имени или Telegram ID;
- самое высокое качество видео в кнопках.

@адрес бота Telegram даёт менять только в @BotFather. Бот подскажет, где это.

## Как это устроено

- Одна программа на Go, без Python и сторонних библиотек в самом боте.
- Качает [yt-dlp](https://github.com/yt-dlp/yt-dlp). Бот раз в день проверяет его обновления и ставит сам, потому что сайты часто меняются.
- Музыка: ссылки Spotify, Apple Music, Deezer, Шазама и Яндекс Музыки, треки, альбомы и плейлисты. Бот берёт название, исполнителя, длительность и обложку из открытых данных площадки, ищет трек одновременно на YouTube и SoundCloud и присылает MP3 320 с тегами и обложкой. Аккаунты не нужны.
- Можно просто написать слова: `Скриптонит положение`. Бот покажет варианты: песню из каталогов Deezer и Apple Music (с правильным названием, длительностью и обложкой) и первые видео с YouTube, если это мем или ролик. Или поделись треком из приложения Шазам.
- Instagram: видео, фото и карусели. Из карусели можно взять всё или одну часть по номеру. Закрытые аккаунты бот не качает: он не входит в аккаунты.
- Фото и видео бот присылает так, как выберешь: обычно, со сжатием Telegram, или файлом, в оригинале.
- В поиске по словам можно листать YouTube вперёд и назад, а кнопка «🔎 Искать в TikTok» открывает поиск ТикТока по тем же словам: нашёл там, кинул ссылку боту.
- Под файлами есть кнопки. Видео: «🎵 Достать звук», «✂️ Обрезать», «⭕ Кружком» и «🎞 Гифкой». Трек: «🎙 Голосовым», «✂️ Обрезать» и «✏️ Название и обложка».
- Для обрезки и гифки пишешь начало и конец: `0:45 1:15`. Гифка бывает до 30 секунд, кружок до минуты.
- Можно прислать свой файл до 20 МБ: видео, аудио, голосовое или кружок. Под ним появятся те же кнопки.
- Скачанные файлы больше 20 МБ бот может хранить на компьютере, чтобы кнопки работали и под ними: час, 12 часов, сутки, неделю, свой срок или совсем не хранить. Срок спросит установщик, потом он меняется в `/settings`. Копии занимают не больше 5 ГБ и удаляются сами.
- Язык у каждого свой: бот смотрит на язык Telegram у человека и отвечает по-русски или по-английски. Поменять можно командой `/language`.
- Версии с логотипом поверх кадра (например, TikTok) бот не берёт.
- Пока файл качается, его можно отменить кнопкой.
- Когда выходит новая версия butterflyNET, бот один раз пишет хозяину, как обновиться. Кнопка «Понятно» убирает напоминание до следующей версии. Обновление трогает только то, что изменилось, а настройки остаются.
- Если трек не нашёлся нигде, бот так и скажет и даст кнопку, чтобы открыть его на исходной площадке.
- Ссылку, скопированную из поиска Яндекса или Google, бот разворачивает сам: если внутри YouTube или другой сайт, качает оттуда.
- Яндекс Музыка открывается только в России и некоторых странах СНГ. Из других стран бот честно скажет, что она недоступна.
- Telegram пускает от бота файлы до 50 МБ. Если файл больше, бот предложит качество пониже.

## Безопасность

- Токен хранится только на твоём компьютере, файл доступен только системе и боту. Бот не пишет токен в журнал.
- В режимах «только я» и «я и список» бот молча не замечает чужих. Настройки меняет только хозяин в любом режиме.
- yt-dlp, deno и ffmpeg скачиваются только с официальных страниц релизов, каждая программа сверяется с контрольной суммой из того же релиза.
- На Linux бот работает от отдельного пользователя без прав, в песочнице systemd, и не может ходить в домашнюю сеть, только в интернет.
- Никаких серверов автора: всё общение идёт напрямую между твоим компьютером, Telegram и сайтами.

## Где что лежит

| Система | Программа и настройки | Автозапуск |
|---|---|---|
| Linux | `/opt/butterflynet`, `/etc/butterflynet`, `/var/lib/butterflynet` | systemd, `butterflynet.service` |
| macOS | `~/Library/Application Support/butterflyNET` | LaunchAgent, работает, пока ты вошёл в систему |
| Windows | `C:\ProgramData\butterflyNET` | Планировщик заданий, задача `butterflyNET`, при включении компьютера |

На Windows и macOS система может предупредить, что программа от неизвестного разработчика: у проекта нет платной подписи. Установщик проверяет контрольную сумму, а исходный код открыт.

## Сборка

```bash
go test ./...
scripts/release.sh v0.1.0
```

---

## English

Your own Telegram bot that downloads by link: YouTube, Instagram (reels, posts, carousels), TikTok, VK Video, Twitch, X (Twitter), Pinterest, SoundCloud, Spotify, Apple Music, Deezer, Shazam and Yandex Music, plus over a thousand more sites through yt-dlp. It runs on your computer, and you decide who may use it: only you, you and a list of people with your own notes, or everyone.

> For personal use and testing only : )
> You are responsible for what you download and from where. Respect site rules and copyright.

Version 0.1 is tested live on Linux (Raspberry Pi 5). It builds for macOS and Windows, but those are not tested live yet: if something goes wrong, open an issue.

**Linux and macOS:**

```bash
curl -fsSL https://github.com/Gosha4len/butterflynet/releases/latest/download/install.sh -o install.sh && sh install.sh
```

**Windows**, PowerShell as administrator:

```powershell
irm https://github.com/Gosha4len/butterflynet/releases/latest/download/install.ps1 -OutFile install.ps1; powershell -ExecutionPolicy Bypass -File .\install.ps1
```

The installer walks you through making the bot in @BotFather, finds your Telegram ID when you tap Start in your new bot, downloads yt-dlp, deno and ffmpeg from their official release pages with checksum checks, and starts the bot with the computer. Run the same command again to update, change the token, see diagnostics or remove it.

The owner changes the bot name, description, avatar, language, who may use it and video quality from Telegram with `/settings`.

Plain words without a link (`Love options bestie`) give a list: the song from the Deezer and Apple Music catalogs, and the first YouTube videos in case it is a meme or a clip. Instagram photos and carousels work too (all parts or one by number). Photos and videos come compressed or as original files, as you choose. Search results can be paged back and forth, and a "Search TikTok" button opens TikTok search for the same words. Files come with buttons. Video: get the sound, cut, send as a circle or a GIF. Track: send as a voice message, cut, change the title and the cover. To cut, write the start and the end: `0:45 1:15`. You can also send the bot your own video, audio, voice message or circle, up to 20 MB, and use the same buttons. Downloaded files over 20 MB can stay on your computer for a time you choose (or not at all), so their buttons work too; copies take 5 GB at most and are deleted by themselves. Everyone gets their own language, Russian or English, taken from their Telegram; `/language` changes it. The owner can invite people with a link: `/settings` → Who may use it → Invite with a link. A link lets in one person, works for 24 hours, can be revoked, and the access can end after a day, a week or a month. Watermarked copies are never picked. A download can be cancelled with a button. When a new butterflyNET is out, the owner gets one message on how to update; an update touches only what changed.

License: MIT.

---

butterflyNET · GHM (Gosha Help Me) · by gosha_4len
