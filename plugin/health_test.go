package plugin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// links: what she was told of its link, in order.
func links(told []string) (out []string) {
	for _, l := range told {
		if b, ok := strings.CutPrefix(l, "plugin_health "); ok {
			var h struct{ Link, Why, Fix string }
			if json.Unmarshal([]byte(b), &h) != nil || h.Link != "well" && (h.Why == "" || h.Fix == "") {
				h.Link = "BAD " + b
			}
			out = append(out, h.Link)
		}
	}
	return
}

// Its link through a bot's life: not set up, a token taken, Telegram away (said after half a minute, not at once), back,
// another program on the same bot, the token refused, disconnected. Each is told once.
func TestItsLinkIsToldWhenItChanges(t *testing.T) {
	f, p := newFake(t, &fakeAPI{})
	p.Start()
	at := func(d time.Duration) { f.clock = f.clock.Add(d); p.Tick(f.clock) }
	end := func(kind int, b string) {
		t.Helper()
		if p.poll == 0 {
			t.Fatal("no poll under way")
		}
		p.Recv(p.poll, kind, []byte(b))
	}
	want := func(w string) {
		t.Helper()
		at(time.Second)
		if got := strings.Join(links(f.told), " "); got != w {
			t.Fatalf("told %q, want %q", got, w)
		}
	}
	ok := "200\n" + `{"ok":true,"result":[]}`
	at(time.Second)
	want("unset")
	if len(f.pending) != 0 {
		t.Fatal("with no token something was asked")
	}
	if err := p.Connect(token); err != nil {
		t.Fatal(err)
	}
	want("unset well")
	end(RecvFailed, "no route")
	want("unset well")
	for i := 0; i < 40 && p.lost.Add(lostAfter).After(f.clock); i++ {
		if at(time.Second); p.poll != 0 {
			end(RecvFailed, "no route")
		}
	}
	want("unset well unreachable")
	at(time.Minute)
	if !strings.Contains(string(f.pending[p.poll]), "timeout=0&") {
		t.Errorf("away, its poll waits for news: %s", f.pending[p.poll])
	}
	end(RecvAnswer, ok)
	want("unset well unreachable well")
	if !strings.Contains(string(f.pending[p.poll]), "timeout=50&") {
		t.Errorf("CONTROL: well, its poll is long: %s", f.pending[p.poll])
	}
	end(RecvAnswer, "409\n"+`{"ok":false,"description":"terminated by other getUpdates request"}`)
	want("unset well unreachable well refused")
	at(time.Minute)
	end(RecvAnswer, ok)
	want("unset well unreachable well refused well")
	end(RecvAnswer, "401\n"+`{"ok":false}`)
	want("unset well unreachable well refused well refused")
	p.Disconnect()
	want("unset well unreachable well refused well refused unset")
	f.secretSeen(t)
}
