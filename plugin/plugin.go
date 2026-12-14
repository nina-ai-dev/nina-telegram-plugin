// Package plugin is the Telegram plugin: Nina's own Telegram bot, as a channel on her channel layer (nina-live
// docs/design/channels.md). It carries only Telegram's transport; whom she answers, how often, what she keeps and
// how she answers are hers (nina-live chat/).
//
// On Nina's plugin contract (nina-live wasmplug/ABI.md), driven by her calls and no goroutines of its own:
//
//   - Tick, every second: when no poll is under way and one is due, a long poll (getUpdates, Telegram holding it up
//     to 50 s) started through http_start, so a waiting poll never holds the module;
//   - Recv, the poll's end: each update's message mapped to her message model (a private chat is direct, a group or
//     supergroup a group; @her and replies to hers marked) and told to her (chat_in); the offset kept in its settings,
//     so a message is never told twice; refusals and failures waited out (a 429's retry_after, a growing backoff);
//   - UI: her calls to /chat/send (sendMessage, replying in a group) and /chat/typing (sendChatAction), and its
//     card's /ui/state, /ui/token (checked with getMe, then kept by Nina in its settings, mode 600), /ui/disconnect.
//
// The bot's token is its only secret: never answered to the card, never in its log or its errors (clean).
package plugin

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultAPI is Telegram's Bot API.
	DefaultAPI = "https://api.telegram.org"
	// PollWait: how long Telegram holds a getUpdates when there is nothing new (seconds).
	PollWait = 50
	// Limit: updates asked at once (1 after an answer too large for its in-buffer).
	Limit = 20
	// MaxPart: a Telegram message's length in UTF-16 units; a longer answer goes as several.
	MaxPart                  = 4096
	firstBackoff, maxBackoff = 2 * time.Second, 60 * time.Second
)

// States.
const (
	NoToken = ""        // nothing to do until the person pastes a token
	Polling = "polling" // reading the bot's messages
	Waiting = "waiting" // a failure waited out (Why)
	Refused = "refused" // Telegram refused the token: until a new one
)

// Plugin is its state: bounded (its buffers made once).
type Plugin struct {
	H   Host
	API string // the Bot API's base ("" Telegram's)

	token    string
	botID    string
	botName  string // its username (@ without)
	botTitle string // its first name
	privacy  bool   // its privacy mode is on (can_read_all_group_messages false)
	offset   int64  // the next update wanted

	state    string
	why      string // the last failure, said on its card (no token in it)
	poll     uint32 // the poll under way (0 none)
	due      time.Time
	backoff  time.Duration
	limit    int
	received int // messages told to her since it started
	webhook  bool

	check selfCheck // health.go
	lost  time.Time // no good answer since (zero: none lost)
	taken bool      // another program reads this bot's messages (409)

	val  [32 << 10]byte // a value read from a JSON document
	out  [64 << 10]byte // an answer of Telegram's, read now
	cfg  [2 << 10]byte
	word [256]byte
	msg  []byte // a message told to her (made once, grown to its largest)
	req  []byte
}

func (p *Plugin) api() string {
	if p.API != "" {
		return p.API
	}
	return DefaultAPI
}

// clean: a text without the bot's token (or a token being tried).
func (p *Plugin) clean(s string, also ...string) string {
	for _, t := range append(also, p.token) {
		if t != "" {
			s = strings.ReplaceAll(s, t, "<token>")
		}
	}
	return s
}

func (p *Plugin) log(line string) { p.H.Log(p.clean(line)) }

// value: the value at path in doc (nil: missing), a view of its buffer valid until the next.
func (p *Plugin) value(doc []byte, path string) []byte {
	n, err := p.H.JSON(doc, path, p.val[:])
	if err != nil {
		return nil
	}
	return p.val[:n]
}

func (p *Plugin) str(doc []byte, path string) string { return string(p.value(doc, path)) }

func (p *Plugin) num(doc []byte, path string) (int64, bool) {
	v, err := strconv.ParseInt(string(p.value(doc, path)), 10, 64)
	return v, err == nil
}

// Start reads its settings: a token kept, its bot and the offset; polling from its first tick.
func (p *Plugin) Start() error {
	p.limit, p.state = Limit, NoToken
	n, err := p.H.ConfigGet(p.cfg[:])
	if err != nil || n == 0 {
		return err
	}
	c := p.cfg[:n]
	p.token, p.botID, p.botName, p.botTitle = p.str(c, "token"), p.str(c, "bot_id"), p.str(c, "bot"), p.str(c, "bot_title")
	p.privacy = p.str(c, "privacy") == "true"
	p.offset, _ = p.num(c, "offset")
	if p.token != "" {
		p.state = Polling
	}
	return nil
}

func (p *Plugin) save() error {
	b := append(p.cfg[:0], '{')
	b = jfield(b, "token", p.token)
	b = jint(b, "offset", p.offset)
	b = jfield(b, "bot_id", p.botID)
	b = jfield(b, "bot", p.botName)
	b = jfield(b, "bot_title", p.botTitle)
	b = jbool(b, "privacy", p.privacy)
	b = append(b, '}')
	if err := p.H.ConfigSet(b); err != nil {
		p.log("its settings not kept: " + err.Error())
		return err
	}
	return nil
}

// Tick starts a poll when one is due.
func (p *Plugin) Tick(now time.Time) {
	p.judge(now)
	if p.token == "" || p.poll != 0 || p.state == Refused || now.Before(p.due) {
		return
	}
	r := append(p.req[:0], "GET "...)
	r = append(r, p.api()...)
	r = append(r, "/bot"...)
	r = append(r, p.token...)
	r = append(r, "/getUpdates?timeout="...)
	wait := int64(PollWait)
	if p.check.now.link != "well" { // its link not known, or not well: answered at once, not after a quiet minute
		wait = 0
	}
	r = strconv.AppendInt(r, wait, 10)
	r = append(r, "&limit="...)
	r = strconv.AppendInt(r, int64(p.limit), 10)
	if p.offset > 0 {
		r = append(r, "&offset="...)
		r = strconv.AppendInt(r, p.offset, 10)
	}
	r = append(r, "&allowed_updates=%5B%22message%22%5D\nNina-Timeout: "...)
	r = strconv.AppendInt(r, wait+15, 10)
	r = append(r, "\n\n"...)
	p.req = r
	id, err := p.H.HTTPStart(r)
	if err != nil {
		p.retry(now, "its poll not started: "+err.Error())
		return
	}
	p.poll = id
}

// retry: a failure waited out, longer each time (2 s doubling to a minute).
func (p *Plugin) retry(now time.Time, why string) {
	p.backoff = min(max(2*p.backoff, firstBackoff), maxBackoff)
	p.waitFor(now, p.backoff, why)
}

func (p *Plugin) waitFor(now time.Time, d time.Duration, why string) {
	why = p.clean(why)
	changed := p.why != why || p.state != Waiting
	p.state, p.why, p.due = Waiting, why, now.Add(d)
	if changed {
		p.log(why)
		p.event()
	}
}

// Recv is a request's end (nina_recv): the poll's answer, read.
func (p *Plugin) Recv(id uint32, kind int, b []byte) {
	if id == 0 || id != p.poll {
		return
	}
	p.poll = 0
	now := p.H.Now()
	switch kind {
	case RecvFailed:
		p.heard(now, false)
		p.retry(now, "no answer from Telegram: "+string(b))
		return
	case RecvRefused: // more than its in-buffer: fewer at once; one alone too large is skipped
		if p.limit == 1 && p.offset > 0 {
			p.log("an update larger than the module's buffer skipped: " + strconv.FormatInt(p.offset, 10))
			p.offset++
			p.save()
		}
		p.limit, p.due = 1, now
		return
	case RecvAnswer:
	default:
		return
	}
	status, body := 0, b
	if i := indexByte(b, '\n'); i > 0 {
		status, _ = strconv.Atoi(string(b[:i]))
		body = b[i+1:]
	}
	switch {
	case status == 200 && string(p.value(body, "ok")) == "true":
		p.heard(now, true)
		p.taken = false
		p.updates(body)
		p.backoff, p.due, p.limit = 0, now, Limit
		if p.state != Polling || p.why != "" {
			p.state, p.why = Polling, ""
			p.event()
		}
	case status == 401 || status == 404:
		p.state, p.why = Refused, "Telegram refused the bot's token ("+strconv.Itoa(status)+"): paste a new one from @BotFather"
		p.log(p.why)
		p.event()
	case status == 409:
		desc := p.str(body, "description")
		if strings.Contains(desc, "webhook") && !p.webhook {
			p.webhook = true // set elsewhere once: deleted, so that getUpdates works
			p.call("deleteWebhook", []byte(`{"drop_pending_updates":false}`))
			p.due = now
			return
		}
		p.taken = true
		p.waitFor(now, 30*time.Second, "another program reads this bot's messages (409: "+desc+"): only one may")
	case status == 429:
		ra, ok := p.num(body, "parameters.retry_after")
		if !ok || ra < 1 {
			ra = 5
		}
		p.heard(now, true)
		p.waitFor(now, time.Duration(ra)*time.Second, "Telegram asks it to wait "+strconv.FormatInt(ra, 10)+" s (429)")
	default:
		p.heard(now, false)
		p.retry(now, "Telegram answered "+strconv.Itoa(status)+": "+p.str(body, "description"))
	}
}

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}

// updates tells her each message of a getUpdates answer, and keeps the offset past them.
func (p *Plugin) updates(doc []byte) {
	n, _ := p.num(doc, "result#")
	last := p.offset
	for i := int64(0); i < n; i++ {
		at := "result." + strconv.FormatInt(i, 10) + "."
		id, ok := p.num(doc, at+"update_id")
		if !ok {
			continue
		}
		if id+1 > last {
			last = id + 1
		}
		p.message(doc, at+"message.")
	}
	if last != p.offset {
		p.offset = last
		p.save()
	}
}

// message maps one of Telegram's messages to hers and tells her.
func (p *Plugin) message(doc []byte, m string) {
	mid := p.str(doc, m+"message_id")
	if mid == "" {
		return // not a message (another kind of update)
	}
	kind := ""
	switch p.str(doc, m+"chat.type") {
	case "private":
		kind = "direct"
	case "group", "supergroup":
		kind = "group"
	default:
		return // a channel's post: not a conversation of hers
	}
	text, ents := p.str(doc, m+"text"), "entities"
	if text == "" {
		text, ents = p.str(doc, m+"caption"), "caption_entities"
	}
	typ := "text"
	for _, k := range [...]struct{ field, typ string }{{"voice", "voice"}, {"audio", "voice"}, {"photo", "image"},
		{"video", "video"}, {"video_note", "video"}, {"animation", "video"}, {"document", "document"}, {"sticker", "sticker"}} {
		if p.value(doc, m+k.field) != nil {
			typ = k.typ
			break
		}
	}
	if typ == "text" && text == "" {
		return // a service message (someone joined, a title changed): nothing said
	}
	chat := p.str(doc, m+"chat.id")
	chatName := p.str(doc, m+"chat.title")
	if kind == "direct" {
		chatName = p.name(doc, m+"chat.")
	}
	b := append(p.msg[:0], '{')
	b = jfield(b, "chat", chat)
	b = jfield(b, "chat_name", chatName)
	b = jfield(b, "kind", kind)
	b = jfield(b, "id", mid)
	b = jfield(b, "sender", p.str(doc, m+"from.id"))
	b = jfield(b, "from", p.name(doc, m+"from."))
	b = jfield(b, "text", text)
	b = jfield(b, "type", typ)
	if at, ok := p.num(doc, m+"date"); ok {
		b = jint(b, "at", at)
	}
	if r := p.str(doc, m+"reply_to_message.message_id"); r != "" {
		b = jfield(b, "reply_to", r)
		if p.botID != "" && p.str(doc, m+"reply_to_message.from.id") == p.botID {
			b = jbool(b, "reply_to_her", true)
		}
	}
	if p.mentions(doc, m+ents, text) {
		b = jbool(b, "mentions_her", true)
	}
	if p.str(doc, m+"from.is_bot") == "true" {
		b = jbool(b, "bot", true)
	}
	b = append(b, '}')
	p.msg = b
	n, err := p.H.ChatIn(b, p.word[:])
	if err != nil {
		p.log("a message not taken by her: " + err.Error())
		return
	}
	_ = n
	p.received++
}

// name: a person's (or a private chat's) name: first and last, else @username.
func (p *Plugin) name(doc []byte, at string) string {
	n := strings.TrimSpace(p.str(doc, at+"first_name") + " " + p.str(doc, at+"last_name"))
	if n == "" {
		if u := p.str(doc, at+"username"); u != "" {
			n = "@" + u
		}
	}
	return n
}

// mentions: the message names her bot (@its username, a command for it, a mention of its account).
func (p *Plugin) mentions(doc []byte, ents, text string) bool {
	if p.botName == "" {
		return false
	}
	at := "@" + strings.ToLower(p.botName)
	n, _ := p.num(doc, ents+"#")
	for j := int64(0); j < n; j++ {
		e := ents + "." + strconv.FormatInt(j, 10) + "."
		off, ok1 := p.num(doc, e+"offset")
		ln, ok2 := p.num(doc, e+"length")
		switch p.str(doc, e+"type") {
		case "mention":
			if s, ok := utf16Slice(text, int(off), int(ln)); ok1 && ok2 && ok && strings.ToLower(s) == at {
				return true
			}
		case "bot_command":
			if s, ok := utf16Slice(text, int(off), int(ln)); ok1 && ok2 && ok && strings.HasSuffix(strings.ToLower(s), at) {
				return true
			}
		case "text_mention":
			if p.botID != "" && p.str(doc, e+"user.id") == p.botID {
				return true
			}
		}
	}
	return false
}

// call is a Bot API method answered now (POST, its JSON body): its result's document in p.out, or Telegram's refusal.
func (p *Plugin) call(method string, body []byte) ([]byte, error) {
	return p.callWith(p.token, method, body)
}

func (p *Plugin) callWith(token, method string, body []byte) ([]byte, error) {
	r := append(p.req[:0], "POST "...)
	r = append(r, p.api()...)
	r = append(r, "/bot"...)
	r = append(r, token...)
	r = append(r, '/')
	r = append(r, method...)
	r = append(r, "\nContent-Type: application/json\n\n"...)
	r = append(r, body...)
	p.req = r
	status, n, err := p.H.HTTP(r, p.out[:])
	if err != nil {
		return nil, errors.New(p.clean("Telegram not reached: "+err.Error(), token))
	}
	doc := p.out[:n]
	if status != 200 || string(p.value(doc, "ok")) != "true" {
		d := p.str(doc, "description")
		if d == "" {
			d = "status " + strconv.Itoa(status)
		}
		return doc, &apiError{status, p.clean(d, token)}
	}
	return doc, nil
}

type apiError struct {
	status int
	desc   string
}

func (e *apiError) Error() string { return "Telegram: " + e.desc }

// Send posts her text to a chat, as replies to replyTo when given; a text longer than a message goes as several. Its
// first message's id.
func (p *Plugin) Send(chat, text, replyTo string) (string, error) {
	if p.token == "" {
		return "", errors.New("no bot connected")
	}
	first := ""
	for _, part := range split(text, MaxPart) {
		b := append([]byte(nil), '{')
		b = jkey(b, "chat_id")
		if numeric(chat) {
			b = append(b, chat...)
		} else {
			b = jstr(b, chat)
		}
		b = jfield(b, "text", part)
		if replyTo != "" && first == "" && numeric(replyTo) {
			b = append(jkey(b, "reply_parameters"), `{"message_id":`...)
			b = append(append(b, replyTo...), `,"allow_sending_without_reply":true}`...)
		}
		b = append(b, '}')
		doc, err := p.call("sendMessage", b)
		if err != nil {
			return first, err
		}
		if first == "" {
			first = p.str(doc, "result.message_id")
		}
	}
	return first, nil
}

// split cuts text into parts of at most n UTF-16 units, at a line or a space where it can.
func split(text string, n int) []string {
	var out []string
	for utf16Len(text) > n {
		cut, u := 0, 0
		for i, r := range text {
			w := 1
			if r >= 0x10000 {
				w = 2
			}
			if u+w > n {
				cut = i
				break
			}
			u += w
		}
		at := cut
		if k := strings.LastIndexAny(text[:cut], "\n "); k > cut/2 {
			at = k + 1
		}
		out = append(out, strings.TrimRight(text[:at], " \n"))
		text = text[at:]
	}
	return append(out, text)
}

// Typing shows "typing…" in a chat (a failure ignored).
func (p *Plugin) Typing(chat string) {
	if p.token == "" || !numeric(chat) {
		return
	}
	b := append(append(append([]byte(nil), `{"chat_id":`...), chat...), `,"action":"typing"}`...)
	p.call("sendChatAction", b)
}

// Connect checks a token with getMe and, once Telegram knows it, keeps it: its bot polled from now on.
func (p *Plugin) Connect(token string) error {
	token = strings.TrimSpace(token)
	if !tokenShape(token) {
		return errors.New("that is not a bot token: @BotFather gives one like 123456789:AA… (digits, a colon, 35 letters)")
	}
	doc, err := p.callWith(token, "getMe", []byte("{}"))
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && (ae.status == 401 || ae.status == 404) {
			return errors.New("Telegram does not know this token: copy it again from @BotFather")
		}
		return err
	}
	id, name, title := p.str(doc, "result.id"), p.str(doc, "result.username"), p.str(doc, "result.first_name")
	privacy := p.str(doc, "result.can_read_all_group_messages") != "true"
	if p.poll != 0 {
		p.H.HTTPCancel(p.poll)
		p.poll = 0
	}
	same := id == p.botID
	p.token, p.botID, p.botName, p.botTitle, p.privacy = token, id, name, title, privacy
	if !same {
		p.offset = 0
	}
	p.taken = false
	p.heard(p.H.Now(), true) // getMe answered
	p.state, p.why, p.due, p.backoff, p.webhook, p.limit = Polling, "", time.Time{}, 0, false, Limit
	if err := p.save(); err != nil {
		return errors.New("Nina did not keep the token: " + err.Error())
	}
	p.log("connected to its bot @" + name)
	p.event()
	return nil
}

// tokenShape: digits, a colon, and Telegram's 35 (or so) letters, digits, - and _.
func tokenShape(t string) bool {
	id, key, ok := strings.Cut(t, ":")
	if !ok || len(id) < 5 || len(id) > 20 || len(key) < 30 || len(key) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Disconnect forgets the token and its bot (her kept messages stay hers).
func (p *Plugin) Disconnect() error {
	if p.poll != 0 {
		p.H.HTTPCancel(p.poll)
		p.poll = 0
	}
	p.token, p.botID, p.botName, p.botTitle, p.privacy, p.offset = "", "", "", "", false, 0
	p.state, p.why = NoToken, ""
	if err := p.H.ConfigSet([]byte("{}")); err != nil {
		return err
	}
	p.log("disconnected: its token forgotten")
	p.event()
	return nil
}

// State is what its card shows (never the token).
func (p *Plugin) State() []byte {
	b := append([]byte(nil), '{')
	b = jbool(b, "connected", p.token != "" && p.state != Refused)
	b = jfield(b, "state", p.state)
	if p.botName != "" {
		b = jfield(b, "bot", "@"+p.botName)
		b = jfield(b, "title", p.botTitle)
		b = jfield(b, "link", "https://t.me/"+p.botName)
		b = jbool(b, "privacy", p.privacy)
	}
	b = jfield(b, "error", p.why)
	b = jbool(b, "polling", p.poll != 0)
	b = jint(b, "received", int64(p.received))
	b = jfield(b, "channel", "telegram")
	return append(b, '}')
}

// event tells its card its state (plugin_event telegram_state).
func (p *Plugin) event() {
	b := append([]byte(`{"kind":"telegram_state","data":`), p.State()...)
	if err := p.H.Tell("plugin_event", append(b, '}')); err != nil {
		p.log("its card not told: " + err.Error())
	}
}

// UI answers her calls (/chat/send, /chat/typing) and its card's (/ui/…).
func (p *Plugin) UI(method, path string, body []byte) (int, []byte) {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	if method != "POST" {
		return 405, []byte("POST")
	}
	switch path {
	case "/chat/send":
		chat, text, reply := p.str(body, "chat"), p.str(body, "text"), p.str(body, "reply_to")
		if chat == "" || strings.TrimSpace(text) == "" {
			return 400, []byte("chat and text")
		}
		id, err := p.Send(chat, text, reply)
		if err != nil {
			return 502, []byte(err.Error())
		}
		return 200, append(jstr(append([]byte(nil), `{"id":`...), id), '}')
	case "/chat/typing":
		p.Typing(p.str(body, "chat"))
		return 200, []byte("{}")
	case "/ui/state":
		p.event()
		return 200, p.State()
	case "/ui/token":
		if err := p.Connect(p.str(body, "token")); err != nil {
			return 400, []byte(p.clean(err.Error()))
		}
		return 200, p.State()
	case "/ui/disconnect":
		if err := p.Disconnect(); err != nil {
			return 500, []byte(err.Error())
		}
		return 200, p.State()
	}
	return 404, []byte("no " + path)
}
