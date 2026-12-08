// nina-telegram-card: the Telegram plugin's card on her Settings (cards.json, settings: true). The bot's token (a
// password field, sent once to the plugin's module, which checks it with Telegram and has Nina keep it; never shown
// again), the bot's @name and its t.me link, and Disconnect; then her side of the channel, which is Nina's (nina-live
// chat/): whom she answers and the chats she has seen there, each approved or not, on her screen or not. It talks to
// the module through her panel (plugin_call to its /ui/…; its state back as plugin events "telegram_state") and to
// her channel layer by her actions chat_state and chat_set (its state back as the plugin's "chat_state" events).
await customElements.whenDefined("nina-whatsapp-card"); // nina-cards.js loaded: window.Nina is there
const { Base, api, stream } = window.Nina;
const PLUGIN = "telegram", CHANNEL = "telegram";
const call = (path, body) => api("/api/do", { action: "plugin_call", arg: JSON.stringify({ plugin: PLUGIN, path, body: body || {} }) });
const chatDo = (action, body) => api("/api/do", { action, arg: JSON.stringify({ channel: CHANNEL, ...(body || {}) }) });
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
const when = (s) => s ? new Date(s * 1000).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }) : "";

class NinaTelegramCard extends Base {
  get css() {
    return `
      .chats { display: flex; flex-direction: column; gap: 4px; margin: 6px 0; max-height: 40vh; overflow-y: auto; }
      .c { display: flex; align-items: center; gap: 10px; background: rgba(0,0,0,.35); border-radius: 10px; padding: 6px 12px; }
      .c .n { flex: 1; min-width: 0; } .c .n small { display: block; opacity: .7; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
      .c.waiting { background: rgba(160,110,20,.45); } .c label { white-space: nowrap; font-size: .85em; }
      .row input.tok { flex: 1; } .bot a { color: inherit; } .msg { min-height: 1.2em; } .err { color: #f0a08a; }
      h4 { margin: 10px 0 2px; font-weight: 600; font-size: .95em; } [hidden] { display: none !important; }`;
  }
  setConfig(c) {
    this.c = c || {};
    if (this.root) return;
    const el = this.frame("weather", 2, "mdi:send", "Telegram", "her own Telegram bot: people write to it, she answers");
    el.innerHTML = `
      <div class="off">
        <div class="note">In Telegram, ask <b>@BotFather</b> for <b>/newbot</b> (a name, then a username ending in "bot"); it gives
          a token like <code>123456789:AA…</code>. Paste it here: Nina keeps it, and it is never shown again.</div>
        <div class="row"><label>Token</label><input class="tok" type="password" autocomplete="off" spellcheck="false" placeholder="the token from @BotFather"><button class="connect">Connect</button></div>
      </div>
      <div class="on" hidden>
        <div class="row bot"></div>
        <div class="note privacy"></div>
        <div class="row"><button class="ghost disconnect">Disconnect</button><span class="note">forgets the token</span></div>
      </div>
      <div class="note msg sm"></div>
      <h4>Whom she answers</h4>
      <div class="row"><label>Answer</label><select class="answer">
        <option value="named">direct messages, and in groups when named or replied to</option>
        <option value="direct">direct messages only</option>
        <option value="none">nobody (she keeps and reads them)</option></select></div>
      <div class="row"><label>Any chat</label><input class="open" type="checkbox"><span class="note">answer every chat, not only those approved below (anyone can find a bot)</span></div>
      <h4>Chats</h4><div class="chats"></div>`;
    const q = (x) => this.root.querySelector(x);
    q(".connect").addEventListener("click", () => {
      const t = q(".tok").value.trim();
      q(".tok").value = ""; // the field never keeps it
      this.act("checking it with Telegram…", () => call("/ui/token", { token: t }));
    });
    q(".disconnect").addEventListener("click", () => this.act("disconnecting…", () => call("/ui/disconnect")));
    q(".answer").addEventListener("change", () => this.act("", () => chatDo("chat_set", { answer: q(".answer").value })));
    q(".open").addEventListener("change", () => this.act("", () => chatDo("chat_set", { open: q(".open").checked })));
  }
  getCardSize() { return 5; }
  async act(wait, f) {
    const where = this.root.querySelector(".sm");
    where.classList.remove("err"); where.textContent = wait;
    const r = await f().catch((e) => ({ error: String(e) }));
    if (r && r.error) { where.classList.add("err"); where.textContent = r.error; return; }
    where.textContent = "";
  }
  connectedCallback() {
    if (this.listening) return;
    this.listening = true;
    stream().addEventListener("ev", (m) => {
      const e = JSON.parse(m.data);
      if (e.ev !== "plugin" || e.plugin !== PLUGIN) return;
      if (e.event === "telegram_state") this.bot(e.data || e);
      if (e.event === "chat_state") this.chats(e);
    });
    call("/ui/state").then((r) => { if (r && r.error) this.root.querySelector(".sub").textContent = "the Telegram plugin is not running: " + r.error; });
    chatDo("chat_state");
  }
  bot(st) {
    const q = (x) => this.root.querySelector(x);
    const on = !!st.bot && st.state !== "";
    q(".off").hidden = on && st.connected; q(".on").hidden = !on;
    q(".sub").textContent = st.connected ? (st.error ? "now: " + st.error : `connected: ${st.bot}`) : st.error || "not connected";
    if (on) {
      q(".bot").innerHTML = `<label>Bot</label><span>${esc(st.title)} <a href="${esc(st.link)}" target="_blank" rel="noopener">${esc(st.bot)}</a>: open it in Telegram, press Start, then approve the chat below</span>`;
      q(".privacy").textContent = st.privacy
        ? "Privacy mode is on: in groups it sees only commands for it and replies to it. For “Nina, …” in a group: @BotFather /setprivacy → Disable, then add it to the group again (or make it an admin)."
        : "Privacy mode is off: in groups it sees every message (she answers only when named or replied to).";
    }
    if (st.error && !st.connected) { q(".sm").classList.add("err"); q(".sm").textContent = st.error; }
  }
  chats(st) {
    const q = (x) => this.root.querySelector(x), set = st.settings || {};
    q(".answer").value = set.answer || "named"; q(".open").checked = !!set.open;
    const box = q(".chats"); box.replaceChildren();
    if (!(st.chats || []).length) { box.innerHTML = `<div class="note">no chat yet: write to the bot, or add it to a group</div>`; return; }
    for (const c of st.chats) {
      const d = document.createElement("div");
      d.className = "c" + (c.approved ? "" : " waiting");
      d.innerHTML = `<div class="n">${esc(c.name || c.chat)} <small>${c.kind === "group" ? "group" : "direct"} · ${esc(when(c.last))} · ${esc(c.last_from)}: ${esc(c.last_text)}</small></div>
        <label><input type="checkbox" class="ap"${c.approved ? " checked" : ""}${set.open ? " disabled" : ""}> she answers</label>
        <label><input type="checkbox" class="sh"${c.shown ? " checked" : ""}> on her screen</label>`;
      d.querySelector(".ap").addEventListener("change", (ev) => this.act("", () => chatDo("chat_set", { approve: { [c.chat]: ev.target.checked } })));
      d.querySelector(".sh").addEventListener("change", (ev) => this.act("", () => chatDo("chat_set", { show: { [c.chat]: ev.target.checked } })));
      box.append(d);
    }
  }
}
customElements.define("nina-telegram-card", NinaTelegramCard);
