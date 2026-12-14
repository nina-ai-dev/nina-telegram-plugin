package plugin

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// A real-shaped token (BotFather's form: the bot's id, a colon, 35 characters); no such bot exists.
const token = "7000000001:AAHk3x9QeZ_test-token-not-real-ab12"

// fakeAPI is Telegram's Bot API as far as the plugin uses it, answering with JSON shaped as Telegram's documentation
// shows it (core.telegram.org/bots/api): getMe, getUpdates (from a queue, past the offset asked), sendMessage,
// sendChatAction, deleteWebhook; another token is 401 Unauthorized.
type fakeAPI struct {
	mu      sync.Mutex
	updates []string // each an Update's JSON, its update_id first
	asked   []string // each getUpdates' query
	sent    []map[string]any
	actions []string
	status  int    // getUpdates' next answer when not 0 (then cleared)
	body    string // with it
	webhook bool   // a webhook is set: getUpdates refused (409) until deleteWebhook
	nextID  int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	method, ok := strings.CutPrefix(r.URL.Path, "/bot"+token+"/")
	if !ok {
		w.WriteHeader(401)
		io.WriteString(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	switch method {
	case "getMe":
		io.WriteString(w, `{"ok":true,"result":{"id":7000000001,"is_bot":true,"first_name":"Nina","username":"nina_home_bot",`+
			`"can_join_groups":true,"can_read_all_group_messages":false,"supports_inline_queries":false,"can_connect_to_business":false,"has_main_web_app":false}}`)
	case "getUpdates":
		f.asked = append(f.asked, r.URL.RawQuery)
		if f.status != 0 {
			w.WriteHeader(f.status)
			io.WriteString(w, f.body)
			f.status = 0
			return
		}
		if f.webhook {
			w.WriteHeader(409)
			io.WriteString(w, `{"ok":false,"error_code":409,"description":"Conflict: can't use getUpdates method while webhook is active; use deleteWebhook to delete the webhook first"}`)
			return
		}
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		var out []string
		for _, u := range f.updates {
			var head struct {
				ID int `json:"update_id"`
			}
			json.Unmarshal([]byte(u), &head)
			if head.ID >= off && len(out) < limit {
				out = append(out, u)
			}
		}
		io.WriteString(w, `{"ok":true,"result":[`+strings.Join(out, ",")+`]}`)
	case "deleteWebhook":
		f.webhook = false
		io.WriteString(w, `{"ok":true,"result":true,"description":"Webhook was deleted"}`)
	case "sendMessage":
		var m map[string]any
		json.Unmarshal(body, &m)
		f.sent = append(f.sent, m)
		f.nextID++
		chat, _ := m["chat_id"].(float64)
		io.WriteString(w, `{"ok":true,"result":{"message_id":`+strconv.Itoa(900+f.nextID)+`,"from":{"id":7000000001,"is_bot":true,"first_name":"Nina","username":"nina_home_bot"},`+
			`"chat":{"id":`+strconv.FormatFloat(chat, 'f', -1, 64)+`,"type":"private"},"date":1765195300,"text":"x"}}`)
	case "sendChatAction":
		f.actions = append(f.actions, string(body))
		io.WriteString(w, `{"ok":true,"result":true}`)
	default:
		w.WriteHeader(404)
		io.WriteString(w, `{"ok":false,"error_code":404,"description":"Not Found"}`)
	}
}

// fake is a test's Nina: her JSON facility (as wasmplug's Lookup answers), her http (to the fake API), http_start's
// requests held until the test ends them (run), chat_in's messages, its settings in memory, her log and its events.
type fake struct {
	srv     *httptest.Server
	config  []byte
	pending map[uint32][]byte
	next    uint32
	chats   []map[string]any
	word    string // her word on a message ("" answering)
	told    []string
	logged  []string
	clock   time.Time
}

func newFake(t *testing.T, api *fakeAPI) (*fake, *Plugin) {
	t.Helper()
	f := &fake{srv: httptest.NewServer(api), pending: map[uint32][]byte{}, clock: time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)}
	t.Cleanup(f.srv.Close)
	return f, &Plugin{H: f, API: f.srv.URL}
}

func (h *fake) JSON(doc []byte, path string, out []byte) (int, error) {
	d := json.NewDecoder(bytes.NewReader(doc))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return 0, err
	}
	cnt := strings.HasSuffix(path, "#")
	path = strings.TrimSuffix(strings.TrimSuffix(path, "#"), ".")
	if path != "" {
		for _, seg := range strings.Split(path, ".") {
			switch x := v.(type) {
			case map[string]any:
				var ok bool
				if v, ok = x[seg]; !ok {
					return 0, errors.New("json: no such value")
				}
			case []any:
				i, err := strconv.Atoi(seg)
				if err != nil || i < 0 || i >= len(x) {
					return 0, errors.New("json: no such value")
				}
				v = x[i]
			default:
				return 0, errors.New("json: no such value")
			}
		}
	}
	var b []byte
	switch x := v.(type) {
	case string:
		if cnt {
			return 0, errors.New("json: not an array or object")
		}
		b = []byte(x)
	case map[string]any:
		if cnt {
			b = []byte(strconv.Itoa(len(x)))
		} else {
			b, _ = json.Marshal(x)
		}
	case []any:
		if cnt {
			b = []byte(strconv.Itoa(len(x)))
		} else {
			b, _ = json.Marshal(x)
		}
	default:
		b, _ = json.Marshal(x)
	}
	if len(b) > len(out) {
		return 0, errors.New("needs " + strconv.Itoa(len(b)) + " bytes")
	}
	return copy(out, b), nil
}

// do sends a module's request ("METHOD URL\n" + headers + "\n" + body) as Nina's http facility does.
func (h *fake) do(req []byte) (*http.Response, error) {
	head, body, _ := bytes.Cut(req, []byte("\n\n"))
	lines := strings.Split(string(head), "\n")
	method, url, _ := strings.Cut(lines[0], " ")
	r, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for _, l := range lines[1:] {
		if k, v, ok := strings.Cut(l, ":"); ok && k != "Nina-Timeout" {
			r.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	return http.DefaultClient.Do(r)
}

func (h *fake) HTTP(req, out []byte) (int, int, error) {
	resp, err := h.do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if len(b) > len(out) {
		return 0, 0, errors.New("needs " + strconv.Itoa(len(b)) + " bytes")
	}
	return resp.StatusCode, copy(out, b), nil
}

func (h *fake) HTTPStart(req []byte) (uint32, error) {
	h.next++
	h.pending[h.next] = bytes.Clone(req)
	return h.next, nil
}

func (h *fake) HTTPCancel(id uint32) { delete(h.pending, id) }

// run ends every request under way: sent now, its answer to Recv as nina_recv would bring it.
func (h *fake) run(p *Plugin) int {
	n := 0
	for id, req := range h.pending {
		delete(h.pending, id)
		n++
		resp, err := h.do(req)
		if err != nil {
			p.Recv(id, RecvFailed, []byte(err.Error()))
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		p.Recv(id, RecvAnswer, append([]byte(strconv.Itoa(resp.StatusCode)+"\n"), b...))
	}
	return n
}

func (h *fake) ChatIn(msg, out []byte) (int, error) {
	var m map[string]any
	if err := json.Unmarshal(msg, &m); err != nil {
		return 0, errors.New("chat_in: a message's JSON: " + err.Error())
	}
	h.chats = append(h.chats, m)
	return copy(out, firstOf(h.word, "answering")), nil
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (h *fake) Tell(action string, arg []byte) error {
	h.told = append(h.told, action+" "+string(arg))
	return nil
}

func (h *fake) ConfigGet(out []byte) (int, error) { return copy(out, h.config), nil }
func (h *fake) ConfigSet(b []byte) error          { h.config = bytes.Clone(b); return nil }
func (h *fake) Log(line string)                   { h.logged = append(h.logged, line) }
func (h *fake) Now() time.Time                    { return h.clock }

func (h *fake) secretSeen(t *testing.T) {
	t.Helper()
	for _, l := range append(append([]string(nil), h.logged...), h.told...) {
		if strings.Contains(l, token) || strings.Contains(l, "AAHk3x9QeZ") {
			t.Errorf("the token in %q", l)
		}
	}
}

// Updates as Telegram's documentation shows them: a private chat's text, a supergroup's message mentioning the bot
// after an emoji (entities count UTF-16 units), a reply to the bot's message, a voice message, a photo with a caption
// naming the bot by a command, a channel's post (not hers), someone joining a group (a service message).
var updates = []string{
	`{"update_id":839513224,"message":{"message_id":12,"from":{"id":5550001,"is_bot":false,"first_name":"Ana","last_name":"Pop","username":"anapop","language_code":"ro"},` +
		`"chat":{"id":5550001,"first_name":"Ana","last_name":"Pop","username":"anapop","type":"private"},"date":1765195200,"text":"Ce vreme e mâine?"}}`,
	`{"update_id":839513225,"message":{"message_id":340,"from":{"id":5550002,"is_bot":false,"first_name":"Bob"},` +
		`"chat":{"id":-1001234567890,"title":"Office \"North\"","type":"supergroup"},"date":1765195210,"text":"👋 @Nina_Home_Bot is the meeting at 3?",` +
		`"entities":[{"offset":3,"length":14,"type":"mention"}]}}`,
	`{"update_id":839513226,"message":{"message_id":341,"from":{"id":5550002,"is_bot":false,"first_name":"Bob"},` +
		`"chat":{"id":-1001234567890,"title":"Office \"North\"","type":"supergroup"},"date":1765195220,"text":"thanks!",` +
		`"reply_to_message":{"message_id":339,"from":{"id":7000000001,"is_bot":true,"first_name":"Nina","username":"nina_home_bot"},` +
		`"chat":{"id":-1001234567890,"title":"Office \"North\"","type":"supergroup"},"date":1765195100,"text":"It is at 3."}}}`,
	`{"update_id":839513227,"message":{"message_id":13,"from":{"id":5550001,"is_bot":false,"first_name":"Ana","last_name":"Pop"},` +
		`"chat":{"id":5550001,"first_name":"Ana","last_name":"Pop","type":"private"},"date":1765195230,` +
		`"voice":{"duration":3,"mime_type":"audio/ogg","file_id":"AwACAgIAAxkBAAIB","file_unique_id":"AgADxx","file_size":12345}}}`,
	`{"update_id":839513228,"message":{"message_id":342,"from":{"id":5550003,"is_bot":false,"first_name":"Cleo","username":"cleo"},` +
		`"chat":{"id":-4001234567,"title":"Family","type":"group"},"date":1765195240,` +
		`"photo":[{"file_id":"AgAC1","file_unique_id":"AQAD1","file_size":1200,"width":90,"height":67}],` +
		`"caption":"/where@nina_home_bot is this?","caption_entities":[{"offset":0,"length":20,"type":"bot_command"}]}}`,
	`{"update_id":839513229,"channel_post":{"message_id":5,"sender_chat":{"id":-1009999999999,"title":"News","type":"channel"},` +
		`"chat":{"id":-1009999999999,"title":"News","type":"channel"},"date":1765195250,"text":"a post"}}`,
	`{"update_id":839513230,"message":{"message_id":343,"from":{"id":5550004,"is_bot":false,"first_name":"Dan"},` +
		`"chat":{"id":-4001234567,"title":"Family","type":"group"},"date":1765195260,` +
		`"new_chat_participant":{"id":5550004,"is_bot":false,"first_name":"Dan"},"new_chat_member":{"id":5550004,"is_bot":false,"first_name":"Dan"},` +
		`"new_chat_members":[{"id":5550004,"is_bot":false,"first_name":"Dan"}]}}`,
}

// The person pastes the token: getMe checks it, Nina keeps it (config_set), its card learns the bot's @name and its
// t.me link, never the token; its long poll starts at the next tick through http_start, and each message of the
// answer is told to her in her model (direct or group, @her and replies to hers marked), the offset kept so that the
// next poll asks past them. CONTROL: a channel's post and a service message are not hers.
func TestItConnectsAndTellsHerTheBotsMessages(t *testing.T) {
	api := &fakeAPI{updates: updates}
	f, p := newFake(t, api)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	p.Tick(f.clock)
	if len(f.pending) != 0 {
		t.Fatal("polled with no token")
	}
	if code, b := p.UI("POST", "/ui/token", []byte(`{"token":" `+token+` "}`)); code != 200 ||
		!strings.Contains(string(b), `"bot":"@nina_home_bot"`) || !strings.Contains(string(b), `"link":"https://t.me/nina_home_bot"`) ||
		!strings.Contains(string(b), `"privacy":true`) {
		t.Fatalf("its token: %d %s", code, b)
	}
	if !strings.Contains(string(f.config), `"token":"`+token+`"`) {
		t.Errorf("Nina keeps: %s", f.config)
	}
	p.Tick(f.clock)
	if len(f.pending) != 1 {
		t.Fatalf("polls under way: %d", len(f.pending))
	}
	for _, req := range f.pending {
		if !strings.Contains(string(req), "/getUpdates?timeout=50&limit=20&allowed_updates=%5B%22message%22%5D\nNina-Timeout: 65\n") {
			t.Errorf("its poll: %q", req)
		}
	}
	p.Tick(f.clock) // a poll under way: no second
	if len(f.pending) != 1 {
		t.Errorf("a second poll while one waits")
	}
	f.run(p)
	if len(f.chats) != 5 {
		t.Fatalf("told her %d messages: %v", len(f.chats), f.chats)
	}
	want := []string{
		`{"at":1765195200,"chat":"5550001","chat_name":"Ana Pop","from":"Ana Pop","id":"12","kind":"direct","sender":"5550001","text":"Ce vreme e mâine?","type":"text"}`,
		`{"at":1765195210,"chat":"-1001234567890","chat_name":"Office \"North\"","from":"Bob","id":"340","kind":"group","mentions_her":true,"sender":"5550002","text":"👋 @Nina_Home_Bot is the meeting at 3?","type":"text"}`,
		`{"at":1765195220,"chat":"-1001234567890","chat_name":"Office \"North\"","from":"Bob","id":"341","kind":"group","reply_to":"339","reply_to_her":true,"sender":"5550002","text":"thanks!","type":"text"}`,
		`{"at":1765195230,"chat":"5550001","chat_name":"Ana Pop","from":"Ana Pop","id":"13","kind":"direct","sender":"5550001","text":"","type":"voice"}`,
		`{"at":1765195240,"chat":"-4001234567","chat_name":"Family","from":"Cleo","id":"342","kind":"group","mentions_her":true,"sender":"5550003","text":"/where@nina_home_bot is this?","type":"image"}`,
	}
	for i, m := range f.chats {
		b, _ := json.Marshal(m)
		if string(b) != want[i] {
			t.Errorf("message %d:\n%s\nwant\n%s", i, b, want[i])
		}
	}
	if !strings.Contains(string(f.config), `"offset":839513231`) {
		t.Errorf("its offset kept: %s", f.config)
	}
	p.Tick(f.clock)
	f.run(p)
	if q := api.asked[len(api.asked)-1]; !strings.Contains(q, "offset=839513231") || len(f.chats) != 5 {
		t.Errorf("the next poll: %q, %d messages", q, len(f.chats))
	}
	// started again (Nina restarted), it goes on from its offset with its bot
	q := &Plugin{H: f, API: f.srv.URL}
	q.Start()
	if !strings.Contains(string(q.State()), `"bot":"@nina_home_bot"`) || q.offset != 839513231 {
		t.Errorf("at its next start: %s offset %d", q.State(), q.offset)
	}
	f.secretSeen(t)
	for _, told := range f.told {
		if !strings.HasPrefix(told, `plugin_event {"kind":"telegram_state","data":{`) && !strings.HasPrefix(told, "plugin_health {") {
			t.Errorf("told: %s", told)
		}
	}
}

// Her answers go out through it: /chat/send replies to the message (reply_parameters) and gives back its id; a long
// answer goes as several messages; /chat/typing is sendChatAction. CONTROL: a Telegram refusal is her failure, with
// Telegram's words and without the token.
func TestHerAnswersGoOutThroughIt(t *testing.T) {
	api := &fakeAPI{}
	_, p := newFake(t, api)
	p.Start()
	p.UI("POST", "/ui/token", []byte(`{"token":"`+token+`"}`))
	code, b := p.UI("POST", "/chat/send", []byte(`{"chat":"-1001234567890","text":"It is at 3, in the \"big\" room.","reply_to":"340"}`))
	if code != 200 || string(b) != `{"id":"901"}` {
		t.Fatalf("send: %d %s", code, b)
	}
	got, _ := json.Marshal(api.sent[0])
	if string(got) != `{"chat_id":-1001234567890,"reply_parameters":{"allow_sending_without_reply":true,"message_id":340},"text":"It is at 3, in the \"big\" room."}` {
		t.Errorf("sendMessage: %s", got)
	}
	long := strings.Repeat("word ", 1000) + strings.Repeat("😀", 100)
	if code, b := p.UI("POST", "/chat/send", []byte(`{"chat":"5550001","text":"`+long+`"}`)); code != 200 || string(b) != `{"id":"902"}` {
		t.Errorf("a long answer: %d %s", code, b)
	}
	if len(api.sent) != 3 {
		t.Fatalf("a long answer in %d messages", len(api.sent)-1)
	}
	joined := ""
	for _, m := range api.sent[1:] {
		s := m["text"].(string)
		if utf16Len(s) > MaxPart {
			t.Errorf("a part of %d UTF-16 units", utf16Len(s))
		}
		if _, ok := m["reply_parameters"]; ok {
			t.Error("a direct answer replying")
		}
		joined += s + " "
	}
	if strings.Count(joined, "word") != 1000 || strings.Count(joined, "😀") != 100 {
		t.Error("a long answer's words lost")
	}
	if code, _ := p.UI("POST", "/chat/typing", []byte(`{"chat":"5550001"}`)); code != 200 || len(api.actions) != 1 || api.actions[0] != `{"chat_id":5550001,"action":"typing"}` {
		t.Errorf("typing: %d %q", code, api.actions)
	}
	p.token = "7000000002:AAHk3x9QeZ_other-token-not-real-ab12"
	if code, b := p.UI("POST", "/chat/send", []byte(`{"chat":"5550001","text":"hi"}`)); code != 502 || string(b) != "Telegram: Unauthorized" {
		t.Errorf("CONTROL: refused: %d %s", code, b)
	}
}

// What goes wrong: a token Telegram does not know is refused (and not kept); a 401 later stops its polling until a
// new token; a 429 is waited out for its retry_after; a webhook set elsewhere is deleted once (getUpdates refuses
// while one is); a network failure waits 2 s, then longer; an answer larger than its in-buffer asks one update at a
// time. Disconnect forgets the token. Never the token in her log or on its card.
func TestFailuresAreWaitedOut(t *testing.T) {
	api := &fakeAPI{updates: updates[:1], webhook: true}
	f, p := newFake(t, api)
	p.Start()
	if code, b := p.UI("POST", "/ui/token", []byte(`{"token":"7000000002:AAHk3x9QeZ_other-token-not-real-ab12"}`)); code != 400 ||
		string(b) != "Telegram does not know this token: copy it again from @BotFather" || f.config != nil {
		t.Errorf("an unknown token: %d %s, kept %s", code, b, f.config)
	}
	if code, b := p.UI("POST", "/ui/token", []byte(`{"token":"hello"}`)); code != 400 || !strings.Contains(string(b), "not a bot token") {
		t.Errorf("not a token: %d %s", code, b)
	}
	p.UI("POST", "/ui/token", []byte(`{"token":"`+token+`"}`))
	p.Tick(f.clock)
	f.run(p) // 409: a webhook; deleted
	if api.webhook {
		t.Fatal("its webhook not deleted")
	}
	p.Tick(f.clock)
	f.run(p)
	if len(f.chats) != 1 {
		t.Fatalf("after the webhook: %d messages", len(f.chats))
	}
	api.status, api.body = 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`
	p.Tick(f.clock)
	f.run(p)
	p.Tick(f.clock.Add(6 * time.Second))
	if len(f.pending) != 0 {
		t.Error("polled before its retry_after")
	}
	p.Tick(f.clock.Add(7 * time.Second))
	if len(f.pending) != 1 {
		t.Error("not polled after its retry_after")
	}
	f.run(p)
	// the network: 2 s, then 4 s
	f.srv.Close()
	p.Tick(f.clock)
	f.run(p)
	if p.state != Waiting || !strings.HasPrefix(p.why, "no answer from Telegram: ") || p.due != f.clock.Add(2*time.Second) {
		t.Errorf("a failure: %s %q %v", p.state, p.why, p.due.Sub(f.clock))
	}
	p.Tick(f.clock.Add(2 * time.Second))
	f.run(p)
	if p.due != f.clock.Add(4*time.Second) {
		t.Errorf("a second failure waits %v", p.due.Sub(f.clock))
	}
	// an answer too large: one at a time
	for id := range f.pending {
		delete(f.pending, id)
	}
	p.Tick(f.clock.Add(10 * time.Second))
	for id := range f.pending {
		delete(f.pending, id)
		p.Recv(id, RecvRefused, []byte("needs 300000 bytes"))
	}
	if p.limit != 1 {
		t.Errorf("after a refusal: limit %d", p.limit)
	}
	// a 401 later: stopped until a new token
	p.Tick(f.clock.Add(time.Minute))
	for id := range f.pending {
		delete(f.pending, id)
		p.Recv(id, RecvAnswer, []byte(`401`+"\n"+`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
	}
	p.Tick(f.clock.Add(2 * time.Minute))
	if p.state != Refused || len(f.pending) != 0 || !strings.Contains(string(p.State()), `"connected":false`) {
		t.Errorf("refused: %s, %d polls", p.State(), len(f.pending))
	}
	if code, b := p.UI("POST", "/ui/disconnect", nil); code != 200 || string(f.config) != "{}" || strings.Contains(string(b), "bot") {
		t.Errorf("disconnect: %d %s, kept %s", code, b, f.config)
	}
	f.secretSeen(t)
	if code, _ := p.UI("GET", "/ui/state", nil); code != 405 {
		t.Error("a GET answered")
	}
}

// A stale answer (a poll cancelled by a new token) is not taken.
func TestAStaleAnswerIsIgnored(t *testing.T) {
	api := &fakeAPI{updates: updates[:1]}
	f, p := newFake(t, api)
	p.Start()
	p.UI("POST", "/ui/token", []byte(`{"token":"`+token+`"}`))
	p.Tick(f.clock)
	var old uint32
	for id := range f.pending {
		old = id
	}
	p.UI("POST", "/ui/token", []byte(`{"token":"`+token+`"}`)) // pasted again: its poll cancelled
	if _, ok := f.pending[old]; ok {
		t.Error("its poll not cancelled")
	}
	p.Recv(old, RecvAnswer, []byte("200\n"+`{"ok":true,"result":[`+updates[0]+`]}`))
	if len(f.chats) != 0 {
		t.Error("a cancelled poll's answer taken")
	}
}

func TestSplitAndUTF16(t *testing.T) {
	if s, ok := utf16Slice("👋 @bot hi", 3, 4); !ok || s != "@bot" {
		t.Errorf("utf16Slice: %q %v", s, ok)
	}
	if _, ok := utf16Slice("short", 3, 9); ok {
		t.Error("out of range taken")
	}
	parts := split(strings.Repeat("a", 10), 4)
	if strings.Join(parts, "") != strings.Repeat("a", 10) || len(parts) != 3 {
		t.Errorf("split: %q", parts)
	}
	sc := bufio.NewScanner(strings.NewReader(string(jstr(nil, "a\"b\\c\n\x01é"))))
	sc.Scan()
	if sc.Text() != `"a\"b\\c\n\u0001é"` {
		t.Errorf("jstr: %s", sc.Text())
	}
}
