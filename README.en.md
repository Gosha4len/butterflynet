<p align="center">
  <img src="docs/hero-en.jpg" alt="butterflyNET: send a link, get the file" width="100%">
</p>

<p align="center">
  <a href="README.md">Русский</a> · <b>English</b>
</p>

<p align="center">
  <a href="https://github.com/Gosha4len/butterflynet/releases/latest"><img src="https://img.shields.io/github/v/release/Gosha4len/butterflynet?label=version&color=6c171b" alt="Latest version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-5f82cf" alt="MIT license"></a>
</p>

A Telegram bot that belongs to you. It runs on your computer, downloads videos and music by link, and answers only the people you let in. No ads, no subscriptions, no one else's server in the middle.

**[Install](#install)** · [What it does](#what-it-does) · [Invite your people](#invite-your-people) · [Security](#security) · [Questions](#questions)

<p align="center">
  <img src="docs/chat-en.jpg" alt="Three examples: choosing quality for a link, finding a song by name, cutting a video with buttons" width="100%">
</p>

## Install

You need Telegram and a computer that stays on while you use the bot. A Raspberry Pi is enough.

**Linux and macOS**, in a terminal:

```bash
curl -fsSL https://github.com/Gosha4len/butterflynet/releases/latest/download/install.sh -o install.sh && sh install.sh
```

**Windows**, in PowerShell as administrator:

```powershell
irm https://github.com/Gosha4len/butterflynet/releases/latest/download/install.ps1 -OutFile install.ps1; powershell -ExecutionPolicy Bypass -File .\install.ps1
```

The installer takes it from there:

1. Shows how to create a bot in [@BotFather](https://t.me/BotFather) and asks for the token.
2. Recognizes you when you tap Start in your new bot.
3. Asks who may use it: only you, you and your people, or everyone.
4. Downloads what it needs and starts the bot together with the computer.

Later the same command updates the bot, changes the token, shows what is wrong and removes it.

> [!NOTE]
> Tested live on Linux (Raspberry Pi 5). There are builds for macOS and Windows, but nobody has tried them on real computers yet. If something goes wrong, open an [issue](https://github.com/Gosha4len/butterflynet/issues).

## What it does

| | |
|---|---|
| **Video** | YouTube, TikTok, VK Video, Twitch, X, Pinterest and [over a thousand more sites](https://github.com/yt-dlp/yt-dlp/blob/master/supportedsites.md). You pick the quality with a button. Watermarked copies are never picked |
| **Instagram** | Reels, photos and carousels: everything at once or one part by number |
| **Music** | A link from Spotify, Apple Music, Deezer, Shazam, Yandex Music or SoundCloud. You get an MP3 320 with the cover and tags |
| **Search by words** | Write `imagine dragons believer` and choose between the song and the videos |
| **Buttons under a video** | Get the sound, cut, make a circle or a GIF |
| **Buttons under a track** | Send as a voice message, cut, change the title and cover |
| **Your own files** | Send a video, audio, voice message or circle up to 20 MB and use the same buttons |
| **No compression** | Photos and videos can come as original files |

## Invite your people

Send the bot `/settings` → Who may use it → Invite with a link. The bot asks if you invite one person or a whole group, makes a card, and you forward it.

- **Access:** for a day, a week, a month or forever.
- **The link:** works for an hour, 24 hours, 3 days or a week.
- **Places:** one link lets in 1, 3, 5 or 10 people.

The bot tells you about everyone who comes in. Whoever is late is told that the link no longer works. You can extend or take back access at any time.

Everyone is answered in their own language, English or Russian. To change it: `/language`.

## Security

- **The token stays with you.** It is kept only on your computer and never written to the log.
- **Strangers are ignored.** Only the owner can change the settings, even when the bot is open to everyone.
- **The author has no servers.** The bot talks directly to Telegram and the sites.
- **Programs are checked.** yt-dlp, deno and ffmpeg come from their official pages, with checksums compared.
- **On Linux the bot is locked in.** It runs as a separate user and cannot reach your home network.

## Questions

<details>
<summary><b>How big can the files be?</b></summary>

Up to 50 MB in one file, that is Telegram's limit. The size is right on the buttons. Anything bigger is marked with ✂️: the bot cuts the video and sends it in parts, with no quality loss. Up to 20 parts, about 1 GB.

It can also send up to 2000 MB as one file. That needs a free Telegram app key: run the installer, choose Big files and follow the steps. If one file does not work out, the bot sends it in parts.

</details>

<details>
<summary><b>Why are there no buttons under a big file?</b></summary>

Telegram gives files back to a bot only up to 20 MB. To get buttons under bigger ones, turn on `/settings` → Keeping files: the bot will keep copies on your computer for as long as you say, up to 30 days. They take 5 GB at most and are deleted by themselves.

</details>

<details>
<summary><b>Where does the music from Spotify and others come from?</b></summary>

The bot reads the title, artist and length from the link, then looks for that track on YouTube and SoundCloud. No accounts needed. If the track is nowhere to be found, the bot says so. Apple Music tracks and albums work, playlists do not. Yandex Music opens only in Russia and some CIS countries.

</details>

<details>
<summary><b>Can it download from a private account?</b></summary>

No. The bot does not sign in anywhere and sees only what is open to everyone.

</details>

<details>
<summary><b>How do I update?</b></summary>

Run the install command again and choose Update. The settings and the list of people stay. When a new version is out, the bot writes to its owner. It checks yt-dlp once a day and updates it without you.

</details>

<details>
<summary><b>The system says the developer is unknown</b></summary>

This happens on Windows and macOS: the project has no paid signature. The installer compares the checksum, and all the code is open.

</details>

<details>
<summary><b>Where does it keep files and settings?</b></summary>

| System | Program and settings | Autostart |
|---|---|---|
| Linux | `/opt/butterflynet`, `/etc/butterflynet`, `/var/lib/butterflynet` | systemd, `butterflynet.service` |
| macOS | `~/Library/Application Support/butterflyNET` | LaunchAgent, while you are logged in |
| Windows | `C:\ProgramData\butterflyNET` | Task Scheduler, the `butterflyNET` task |

</details>

<details>
<summary><b>How do I build it myself?</b></summary>

You need Go. Put in your own version number.

```bash
go test ./...
scripts/release.sh vX.Y.Z
```

</details>

## Data and Telegram

The bot runs on your computer, the author has no server and receives nothing. Everyone who uses the bot can read this with the `/privacy` command.

- **What is kept:** people's Telegram IDs, your notes about them, access periods, invites and the chosen language. There is no download history, but a link that failed to download may stay in the error log.
- **Files** are deleted after sending. Big ones are kept for as long as you chose, so that the buttons under them work.
- **How to delete:** people can do it themselves with the Delete my data button in `/privacy`. Or remove them from the list in `/settings`. The ID, note, language and files go, access ends, and the old link will not let them in again. The link keeps only a fingerprint that does not reveal the ID. Also, the message that they came in may stay in your chat with the bot. Removing the program removes everything except the system log.
- **No encryption:** the settings, the token and the key are plain files protected by access rights. Whoever gets full access to the computer can read them.

You own the bot, so you answer for people's data and for [Telegram's rules for bots](https://telegram.org/tos/bot-developers). Never give the token, `api_id` or `api_hash` to anyone: Telegram treats whatever is done with them as done by you.

butterflyNET uses the Telegram API, but it is not made by Telegram or connected with it.

## Contact

Found a fault, have an idea or a question? Write to [net@gosha4len.com](mailto:net@gosha4len.com) or open an [issue](https://github.com/Gosha4len/butterflynet/issues), everybody can see those. Never send the bot token to anyone. If you found a security hole, please write to the address first.

---

For personal use and testing only : )
You are responsible for what you download and from where. Respect site rules and copyright.

<p align="center"><sub>butterflyNET · GHM (Gosha Help Me) · by gosha_4len · <a href="LICENSE">MIT</a></sub></p>
