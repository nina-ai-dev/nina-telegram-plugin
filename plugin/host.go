package plugin

import "time"

// Host is Nina's facilities as the plugin uses them (nina-live wasmplug/ABI.md); cmd/nina-telegram gives the real ones
// (her imports), the tests a fake.
type Host interface {
	// JSON: the value at path in doc (a string unquoted, else its JSON; path# a count), into out.
	JSON(doc []byte, path string, out []byte) (int, error)
	// HTTP: a request ("METHOD URL\n" + headers + "\n" + body) answered now: its status and body in out.
	HTTP(req []byte, out []byte) (status, n int, err error)
	// HTTPStart: a request sent in the background (http_start); its end comes to Recv with its id.
	HTTPStart(req []byte) (uint32, error)
	// HTTPCancel: a request abandoned; nothing more comes of it.
	HTTPCancel(id uint32)
	// ChatIn: a message to her channel layer (chat_in, its JSON); her word on it in out.
	ChatIn(msg []byte, out []byte) (int, error)
	Tell(action string, arg []byte) error
	ConfigGet(out []byte) (int, error)
	ConfigSet(b []byte) error
	Log(line string)
	Now() time.Time
}

// Kinds of Recv's events (nina_recv).
const (
	RecvRefused = 4 // the answer was larger than the in-buffer ("needs N bytes")
	RecvAnswer  = 5 // "STATUS\n" + body
	RecvFailed  = 6 // the request failed (the network, its wait): why
)
