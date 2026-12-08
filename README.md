# nina-telegram-plugin

Nina's own Telegram bot: people write to it, directly or naming her in a group, and she answers. It uses Telegram's
official **Bot API** (free; no phone number, no public URL: it reads the bot's messages by a long poll).

**What is Nina's, not the plugin's.** This plugin carries only Telegram's transport. Whom she answers, how often,
what she keeps, how she answers (her task runner, with her tools), `chat_read` for her tasks and her screens are
Nina's channel layer, the same for every channel (nina-live `chat/`, `docs/design/channels.md`). The plugin tells her
each message (`chat_in`) and sends what she asks (`/chat/send`, `/chat/typing`).

## Try it

1. In Telegram, open **@BotFather**, send `/newbot`, give it a name ("Nina") and a username ending in `bot`
   (`nina_home_bot`). BotFather answers with a **token** like `123456789:AA…`.
2. Install the plugin in Nina (her Plugins card) and open its card in her Settings. Paste the token, **Connect**.
   Nina checks it with Telegram (`getMe`) and keeps it (in its settings, mode 600); it is never shown again.
3. The card shows the bot's @name and its `t.me` link: open it, press **Start**, write something.
4. The chat appears on the card, waiting: tick **she answers**. From then on she answers there. (Anyone can find a
   bot by its name and write to it: she keeps what strangers write, and answers only the chats you approve, or every
   chat if you tick **Any chat**.)
5. Groups: add the bot to the group and approve the group on the card. She answers a message that names her
   ("Nina", @her bot, a command for it) or replies to hers. With **privacy mode** on (BotFather's default) the bot
   receives in a group only commands for it and replies to it; for "Nina, …" in a group, send BotFather
   `/setprivacy` → Disable and add the bot to the group again, or make it a group admin. The card says which.

**Disconnect** forgets the token. What she kept stays hers (her `chat.db`: 200 messages a chat, 30 days).

**Privacy.** A bot's chats are Telegram cloud chats: not end-to-end encrypted; Telegram's servers see and keep them.

## How it works

A WASM module in Nina's own process, on her plugin contract (nina-live `wasmplug/ABI.md`), with no goroutines:

- **Each second** (`nina_tick`), when no poll is under way: `getUpdates?timeout=50&allowed_updates=["message"]`
  through Nina's `http_start`, so the 50-second wait never holds the module (her calls go on meanwhile).
- **Its answer** (`nina_recv`): each message mapped to her message model and told to her (`chat_in`):
  a private chat is `direct`, a group or supergroup a `group` (a channel's posts and service messages are not hers);
  `mentions_her` from its entities (`mention` and `bot_command` counted in UTF-16 units as Telegram does,
  `text_mention` of its bot); `reply_to_her` when the replied message is its bot's; a caption is the text; voice,
  photos, videos, documents, stickers by their type. The offset is kept in its settings, so a message is never told
  twice, even after a restart.
- **Her answer** (`/chat/send`): `sendMessage`, replying to the message in a group (`reply_parameters`); a longer
  answer than Telegram's 4096 UTF-16 units goes as several messages. `/chat/typing`: `sendChatAction`.
- **Trouble**: a token Telegram refuses (401) stops it until a new one; a webhook set elsewhere is deleted once (a
  bot with a webhook cannot be polled); a 429 waits its `retry_after`; a failure waits 2 s, doubling to a minute; an
  answer larger than its buffer (256 KB) is asked again one update at a time.
- **The token** is its only secret: never answered to its card, never in its log or its errors (every such text has
  it cleaned out; Nina's `http_start` gives failures without their URL).

`plugin/` is the plugin (tested natively against a fake Bot API replaying Telegram's documented JSON), `cmd/nina-telegram`
the module's edge (her imports, its exports), `web/` its card.

## Sizes

The module: 157 KB with TinyGo 0.45 (`-opt=z`), 2.5 MB with Go 1.26. In a Nina-sized process (150 MB live, the
module polling a fake API and telling her 250 messages in 5 s): +6.6 MB RSS with TinyGo, +20.6 MB with Go. The
module imports no fmt, reflect, os, encoding/json or net/http (CI checks).

## Build

TinyGo (its release):

```sh
tinygo build -target=wasip1 -buildmode=c-shared -no-debug -opt=z -o nina-telegram.wasm ./cmd/nina-telegram
```

Go builds it too:

```sh
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o nina-telegram.wasm ./cmd/nina-telegram
```

Tests: `go test ./...` (no connection to Telegram). It needs a Nina with the channel layer (`chat_in`,
`http_start`: nina-live `docs/design/channels.md`).

Licence: GPL-3.0, as nina-live.
