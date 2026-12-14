package plugin

import (
	"strings"
	"time"
)

// Its own self-check (nina-live wasmplug/ABI.md tell("plugin_health"), docs/design/plugin-health.md; the user,
// 2026-12-11: "the person, the director, everybody knows the state of the plugin", and 2026-12-14: "plugins should
// report their state"). Its link is what its polls say:
//
//   - well: Telegram answered a poll, or took a new token;
//   - unset: no bot's token given yet, or the person disconnected it: not set up, no news to them;
//   - refused: Telegram refuses the token, or another program reads this bot's messages;
//   - unreachable: no good answer for half a minute. A wait Telegram asked for (429) is an answer.

const (
	lostAfter = 30 * time.Second
	fixToken  = "paste a bot's token from @BotFather on her Settings, Telegram"
	fixOther  = "stop the other program that uses this bot, or give her a bot of her own (@BotFather)"
	fixReach  = "check her internet connection; she asks Telegram again by herself"
)

// heard: a poll's end. ok: Telegram answered as it should, or asked for a wait.
func (p *Plugin) heard(now time.Time, ok bool) {
	if ok {
		p.lost, p.check.now = time.Time{}, health{link: "well"}
	} else if p.lost.IsZero() {
		p.lost = now
	}
}

// judge: its link now, told when it changed (each tick).
func (p *Plugin) judge(now time.Time) {
	switch {
	case p.token == "":
		p.lost, p.check.now = time.Time{}, health{"unset", "no bot's token is given", fixToken}
	case p.state == Refused:
		p.check.now = health{"refused", p.why, fixToken}
	case p.taken:
		p.check.now = health{"refused", p.why, fixOther}
	case !p.lost.IsZero() && now.Sub(p.lost) >= lostAfter:
		p.check.now = health{"unreachable", p.why, fixReach}
	}
	p.check.tell(now, p.H.Tell, p.log)
}

// health is its link as Nina is told it (tell plugin_health): well, unset, unsigned, unreachable or refused ("" not
// known yet), why, and what the person does about it.
type health struct{ link, why, fix string }

// selfCheck is its link now, and as she was last told it.
type selfCheck struct {
	now, told    health
	after        time.Time // not told again before
	unsetRefused bool      // a Nina from before the value unset: she is told nothing of it
}

// tell tells Nina the link when it is not what she was last told. She is starting ("tell again"): at the next tick. A
// Nina from before plugin_health refuses it: logged once, asked again a minute on; of unset, not asked again at all.
func (c *selfCheck) tell(now time.Time, tell func(string, []byte) error, log func(string)) {
	if c.now.link == "" || c.now == c.told || now.Before(c.after) || c.now.link == "unset" && c.unsetRefused {
		return
	}
	err := tell("plugin_health", append(jfield(jfield(jfield([]byte{'{'}, "link", c.now.link), "why", c.now.why), "fix", c.now.fix), '}'))
	switch {
	case err == nil:
		c.told, c.after = c.now, time.Time{}
	case strings.Contains(err.Error(), "tell again"):
	case c.now.link == "unset":
		c.unsetRefused = true
		log("not set up, and she does not take that word yet (an older Nina): not told (" + err.Error() + ")")
	default:
		if c.after.IsZero() {
			log("its state not told (" + c.now.link + "): " + err.Error())
		}
		c.after = now.Add(time.Minute)
	}
}
