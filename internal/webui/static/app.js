// persona's local page, built around the identity tree. Everything from
// relays or websites is untrusted: it is only ever put into the page
// with textContent, never as HTML.
"use strict";

const $ = (id) => document.getElementById(id);

async function api(path, body) {
  const opts = body === undefined ? {} : {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Persona": "1" },
    body: JSON.stringify(body),
  };
  const asks = body !== undefined && asksSigner(path, body);
  if (asks) signerWaits(1);
  let res;
  try { res = await fetch(path, opts); } finally { if (asks) signerWaits(-1); }
  if (res.status === 204) return null;
  let data = null;
  try { data = await res.json(); } catch (_) { /* not JSON */ }
  if (!res.ok) throw new Error((data && data.error) || ("request failed (" + res.status + ")"));
  return data;
}

// asksSigner tells whether a request has notevault ask the user.
function asksSigner(path, body) {
  if (!state) return false;
  const there = (label) => state.keys.some((k) => k.signer && (k.label === label || k.npub === label));
  switch (path) {
    case "/api/publish": return there(state.acting) && !(body.event && body.event.sig);
    case "/api/grant": return there(state.acting) || there(body.to);
    case "/api/grant/accept": case "/api/grant/withdraw": return there(state.acting);
    case "/api/keys/new": return there(body.under);
    case "/api/signer/keep": return true;
  }
  return false;
}

// signerWaits shows, over any dialog, that the answer is awaited in
// notevault. A rule there may answer at once, so it takes a moment.
let signerPending = 0;
function signerWaits(n) {
  signerPending += n;
  const box = $("signer-wait");
  if (signerPending === 0) { if (box.matches(":popover-open")) box.hidePopover(); return; }
  setTimeout(() => { if (signerPending > 0 && !box.matches(":popover-open")) box.showPopover(); }, 500);
}

function showError(msg) {
  const e = $("error");
  e.textContent = msg || "";
  e.hidden = !msg;
}

// say confirms something that just worked. It stays until it's closed,
// since the user may be in notevault's window when it comes. Inside an
// open dialog, since nothing outside one can be clicked.
function say(msg) {
  const box = $("said");
  if (box.matches(":popover-open")) box.hidePopover();
  $("said-text").textContent = msg;
  (document.querySelector("dialog[open]") || document.body).append(box);
  box.showPopover();
}

function el(tag, text, cls) {
  const e = document.createElement(tag);
  if (text !== undefined && text !== null) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}

const li = (text, cls) => el("li", text, cls);
const span = (text, cls) => el("span", text, cls);

function fill(list, items) { list.replaceChildren(...items); }

function button(text, fn, cls) {
  const b = el("button", text, cls === undefined ? "small" : cls);
  b.type = "button";
  b.addEventListener("click", fn);
  return b;
}

function on(id, ev, fn) { $(id).addEventListener(ev, fn); }

// needsKey marks a button whose action label's key must sign: it shows as
// unavailable while that key is locked (the app refuses it then anyway).
function needsKey(b, label) {
  b.dataset.signs = label;
  lockState(b);
  return b;
}

function lockState(b) {
  const label = b.dataset.signs;
  const k = state && state.keys.find((k) => k.label === label);
  const open = !!(k && k.unlocked);
  b.disabled = !open;
  b.title = open ? "" : k && k.signer ? signerNote(k) : "Unlock " + label + " first: it signs this";
}

// lockWord is a key's state in a word; signerNote is what to do about a
// key in notevault that can't sign now.
function lockWord(k) {
  return !k.signer ? (k.unlocked ? "unlocked" : "locked")
    : { ok: "in notevault", locked: "notevault is locked" }[k.signer] || "notevault is away";
}
function signerNote(k) {
  return {
    locked: "Unlock notevault to sign as " + k.label + ".",
    stopped: "Start notevault to sign as " + k.label + ".",
    denied: "notevault doesn't allow persona any more. Connect it again to sign as " + k.label + ".",
    off: "This key is in notevault. Connect it to sign as " + k.label + ".",
    gone: "notevault doesn't offer this key any more. Turn on \"Apps may ask to sign with this key\" for it there, or take it off the list here.",
  }[k.signer] || "";
}

function applyLocks() {
  document.querySelectorAll("button[data-signs]").forEach(lockState);
}

function ago(iso) {
  const s = Math.round((Date.now() - Date.parse(iso)) / 1000);
  if (s < 90) return "just now";
  if (s < 5400) return Math.round(s / 60) + " min ago";
  if (s < 172800) return Math.round(s / 3600) + " h ago";
  return Math.round(s / 86400) + " days ago";
}

function daysLeft(iso) { return Math.ceil((Date.parse(iso) - Date.now()) / 86400000); }

const short = (npub) => npub ? npub.slice(0, 12) + "…" + npub.slice(-4) : "";
const initial = (label) => (label || "?").slice(0, 1).toUpperCase();
// deviceNames: npub -> what another of your devices calls a key that isn't
// here. Its word only, so it always comes with the device's name.
let deviceNames = {};
const keyName = (label, npub) => label || deviceNames[npub] || short(npub);

// chip shows a grant's state the way the tree and the tables both do.
// A grant from /api/grants says "accepted"; one from /api/tree says
// "active", which is accepted and neither withdrawn nor expired.
// missing: relays that didn't answer, so an acceptance may not be seen.
function grantChip(g, missing) {
  if (g.withdrawn) return span("withdrawn", "chip mute");
  if (g.expired) return span("expired", "chip mute");
  if (!(g.accepted ?? g.active)) {
    if (!missing || !missing.length) return span("not accepted", "chip warn");
    const chip = span("couldn't check", "chip warn");
    chip.title = "No acceptance found, but not every relay answered: " + missing.join(", ");
    return chip;
  }
  if (g.stamping) return span("pending", "chip warn");
  return span("active", "chip ok");
}

// ---- State ----

let state = null;   // /api/state
let held = null;    // /api/tree: label -> grants that key holds
let treeMissing = []; // relays that didn't answer it all
let lastActing = null;

function alertsFor(k) {
  const findings = state && state.report ? state.report.findings : [];
  const n = findings.filter((f) => !f.mine && f.key === k.npub).length;
  return n + state.foreign.filter((f) => f.label === k.label).length;
}

function render(st) {
  const seen = state && state.foreign.map((f) => f.event_id);
  state = st;
  $("version").textContent = st.version;
  $("create").hidden = st.exists;
  $("layout").hidden = !st.exists;
  $("acting-chip").hidden = !st.exists;
  $("lock").hidden = !st.any_unlocked;
  const local = st.keys.filter((k) => !k.signer);
  const open = local.filter((k) => k.unlocked).length;
  $("lockstate").textContent = !local.length ? "" : !open ? "locked"
    : local.length === 1 ? "unlocked" : open + " of " + local.length + " keys unlocked";

  // Every place that names the signing key.
  document.querySelectorAll(".who").forEach((w) => { w.textContent = st.acting; });
  document.querySelectorAll(".avatar").forEach((a) => { a.textContent = initial(st.acting); });
  $("acting-label").textContent = st.acting;
  $("acting-role").textContent = kindOf(st.acting);
  fill($("switch-list"), st.keys.map((k) => {
    const b = button(k.label + " · " + kindOf(k.label) + (k.unlocked ? "" : " · " + lockWord(k)), () => actAs(k.label), "");
    if (k.label === st.acting) b.setAttribute("aria-current", "true");
    const item = li();
    item.append(b);
    return item;
  }));

  renderKeyCard(st);
  renderWatch(st);
  renderAsks(st);
  renderSigner(st);
  renderTree();
  fill($("grant-to-list"), st.keys.filter((k) => k.label !== st.acting).map((k) => {
    const o = el("option");
    o.value = k.label;
    return o;
  }));
  if (lastActing !== null && lastActing !== st.acting) {
    // The lists below are per key: never leave the last key's under this
    // key's name while the relays answer.
    showKnownGrants();
    fill($("event-list"), [li("Asking the relays…", "muted")]);
    refreshGrants();
    refreshEvents();
    renderSites();
  }
  // A grant made on another computer: the lists here don't have it yet.
  if (seen && st.foreign.some((f) => !seen.includes(f.event_id))) { refreshGrants(); refreshTree(); }
  lastActing = st.acting;
  applyLocks();
}

function renderKeyCard(st) {
  $("key-label").textContent = st.acting;
  $("key-role").textContent = kindOf(st.acting);
  const lock = $("key-lock");
  const me = st.keys.find((k) => k.label === st.acting) || {};
  lock.textContent = lockWord(me);
  lock.className = "chip " + (st.unlocked ? "ok" : "mute");
  $("key-npub").textContent = st.npub ? st.npub + (st.created ? " · key " + st.generation + " since " + st.created.slice(0, 10) : "")
    : "Unlock it once to show its npub.";
  $("give").disabled = !st.unlocked;
  $("give").title = st.unlocked ? "" : me.signer ? signerNote(me) : "Unlock " + st.acting + " first";
  $("unlock-form").hidden = st.unlocked || !!me.signer;
  $("signer-note").hidden = !me.signer || st.unlocked;
  $("signer-note-text").textContent = me.signer ? signerNote(me) : "";
  $("signer-note-btn").textContent = me.signer === "gone" ? "Take it off the list" : me.signer === "off" || me.signer === "denied" ? "Connect…" : "Look again";
  $("unlock-note").hidden = st.keys.length < 2;
  $("idle-box").textContent = me.signer ? (st.unlocked
      ? "Kept in notevault: it asks you there about each signature, unless your rules there say otherwise." : signerNote(me)) : st.unlocked
    ? "Locks itself after " + st.idle_minutes + " minutes without use."
    : "Locked: unlock it to sign as " + st.acting + ".";

  $("npub").textContent = st.npub || "unlock once to show its npub";
  $("copy").hidden = !st.npub;
  $("generation").textContent = st.created ? st.generation + " (since " + st.created.slice(0, 10) + ")" : "—";
  $("keystore").textContent = me.signer ? "in notevault" : st.keystore;
  $("backup").hidden = !!me.signer;
  $("relays").textContent = st.relays.join(", ");
  $("publish-btn").textContent = "Sign as " + st.acting + " and publish";
}

function renderWatch(st) {
  const me = st.keys.find((k) => k.label === st.acting) || {};
  const box = $("watch-box");
  const mine = st.report ? st.report.findings.filter((f) => !f.mine && f.key === me.npub) : [];
  const foreign = st.foreign.filter((f) => f.label === st.acting);
  box.className = "box" + (mine.length || foreign.length ? " alert" : "");
  if (mine.length || foreign.length) {
    box.textContent = "Watch: " + (mine.length ? mine.length + " claim(s) about this key that you didn't make. " : "") +
      (foreign.length ? foreign.length + " grant(s) signed by it elsewhere. " : "") + "See the warning at the top.";
  } else if (st.checking) {
    box.textContent = "Watch: checking…";
  } else if (st.watch_error) {
    box.className = "box quiet-box";
    box.textContent = "Watch: the last check failed (" + st.watch_error + ").";
  } else if (!st.report) {
    box.className = "box quiet-box";
    box.textContent = st.watched.length ? "Watch: not checked yet." : "Watch: unlock once so persona knows which keys to watch.";
  } else {
    box.textContent = "Watch: no claims about this key that you didn't make. Checked " + ago(st.report.checked) + "." +
      (st.report.missing ? " " + noAnswer(st.report.missing) : "");
  }

  let status;
  if (st.checking) status = "Checking…";
  else if (st.watch_error) status = "Last check failed: " + st.watch_error;
  else if (!st.report) status = st.watched.length ? "Not checked yet." : "Unlock once so persona knows which keys to watch.";
  else status = "Checked " + ago(st.report.checked) + " for " + st.watched.length + " key(s); " +
    (st.report.alerts ? st.report.alerts + " alert(s)." : "nothing unexpected.") +
    (st.report.missing ? " " + noAnswer(st.report.missing) : "") +
    " Checks every " + st.watch_every_minutes + " min while persona runs.";
  $("watch-status").textContent = status;
  const findings = st.report ? st.report.findings : [];
  fill($("finding-list"), findings.map(finding));
  const alerts = findings.filter((f) => !f.mine);
  $("alerts").hidden = alerts.length === 0;
  fill($("alert-list"), alerts.map(finding));
  fill($("advice"), (st.advice || []).map((a) => li(a)));
  $("foreign").hidden = st.foreign.length === 0;
  fill($("foreign-list"), st.foreign.map(foreignItem));
}

// signedOn says where an event was signed and who says so.
function signedOn(f) {
  return f.via ? f.via + " says it was signed on " + f.device : f.device + " says it signed this";
}

// foreignItem is a grant not made here. Your other device saying it made
// it doesn't clear it: only your answer does.
function foreignItem(f) {
  const item = li(f.label + " granted " + f.grantee + ": " + f.what + " (event " + f.event_id.slice(0, 16) + "…)");
  if (!f.device) return item;
  if (f.answer === "not-me") {
    item.append(el("div", signedOn(f) + ", and you said it wasn't you. Someone may be using " + f.device +
      " or the key: withdraw the grant, and check that device.", "bad"));
    return item;
  }
  const row = el("div", signedOn(f) + ". Was it you? ");
  row.append(button("That was me", () => answerForeign(f, "me"), "quiet small"), " ", button("Not me", () => answerForeign(f, "not-me"), "quiet small"));
  item.append(row);
  return item;
}

async function answerForeign(f, answer) {
  try { render(await api("/api/devices/answer", { id: f.event_id, answer })); showError(""); } catch (e) { showError(e.message); }
}

function finding(f) {
  const item = li();
  const tag = span(f.mine ? "yours" : "alert", "chip " + (f.mine ? "ok" : "bad"));
  const kind = f.claim_type.endsWith("key_successor") ? "accepts the identity of" : "revokes";
  item.append(tag, document.createTextNode(" " + f.attester + " " + kind + " " + f.key + " — " + f.value +
    (f.device ? " (" + signedOn(f) + ")" : "")));
  return item;
}

async function actAs(label) {
  $("switch").open = false;
  try { render(await api("/api/act-as", { label })); showError(""); } catch (e) { showError(e.message); }
}

async function refreshState() {
  try { render(await api("/api/state")); } catch (e) { showError(e.message); }
}

// ---- The identity tree ----

async function refreshTree() {
  if (!state || !state.exists) return;
  try {
    const d = await api("/api/tree");
    keepKnown(held, d);
    held = d.held;
    treeMissing = d.missing;
    $("tree-note").hidden = !d.failed.length && !d.missing.length;
    $("tree-note").textContent = (d.failed.length ? "Couldn't reach the relays for " + d.failed.join(", ") + ". " : "") + noAnswer(d.missing);
  } catch (e) {
    $("tree-note").hidden = false;
    $("tree-note").textContent = "Couldn't reach the relays: " + e.message;
  }
  renderTree();
}

function noAnswer(missing) {
  return missing && missing.length ? "No answer from " + missing.join(", ") + ": something only kept there may be missing here." : "";
}

// keepKnown keeps what was seen before when this answer is incomplete, so
// a relay that's away doesn't move a key out from under its grantor.
function keepKnown(old, d) {
  if (!old || (!d.missing.length && !d.failed.length)) return;
  for (const k of Object.keys(old)) {
    if (!d.held[k]) { if (d.failed.includes(k)) d.held[k] = old[k]; continue; }
    for (const g of old[k]) {
      const i = d.held[k].findIndex((n) => n.id === g.id);
      if (i < 0) d.held[k].push(g);
      else if (g.active && !d.held[k][i].active && !d.held[k][i].withdrawn && !d.held[k][i].expired) d.held[k][i] = g;
    }
  }
}

// Where each key sits comes only from the grants it holds (nothing
// about a key's kind is stored): under the key here it holds its oldest
// live grant from (its main parent), with any other grantors named on
// its row. A key holding nothing live from here stands at the top.
function placement() {
  const parents = {};
  if (!held) return parents;
  const byLabel = Object.fromEntries(state.keys.map((k) => [k.label, k]));
  for (const k of state.keys) {
    const live = (held[k.label] || []).filter((g) => g.active && g.from_label && byLabel[g.from_label] && g.from_label !== k.label)
      .sort((a, b) => a.created - b.created || (a.id < b.id ? -1 : 1));
    const ps = [];
    for (const g of live) if (!ps.some((p) => p.label === g.from_label)) ps.push({ label: g.from_label, grant: g });
    if (ps.length) parents[k.label] = ps;
  }
  return parents;
}

// kindOf describes a key by where it sits: "acts for X", or "identity".
function kindOf(label) {
  const ps = placement()[label];
  return ps ? "acts for " + ps[0].label : "identity";
}

function renderTree() {
  if (!state || !state.exists) return;
  $("acting-role").textContent = $("key-role").textContent = kindOf(state.acting);
  const keys = state.keys;
  const parents = placement();
  const children = {};
  for (const k of keys) {
    const ps = parents[k.label];
    if (ps) (children[ps[0].label] = children[ps[0].label] || []).push({ key: k, grant: ps[0].grant, also: ps.slice(1) });
  }
  // A loop of grants (A under B under A) would hide its keys; they
  // stand at the top instead.
  const shown = new Set();
  const top = keys.filter((k) => !parents[k.label]);
  const reach = (l, seen) => { if (seen.has(l)) return; seen.add(l); (children[l] || []).forEach((c) => reach(c.key.label, seen)); };
  top.forEach((k) => reach(k.label, shown));
  keys.forEach((k) => { if (!shown.has(k.label)) { top.push(k); reach(k.label, shown); } });
  fill($("tree"), top.map((k) => {
    const item = li();
    if (k.label === state.acting) item.className = "current";
    item.append(nodeRow(k, null, []));
    const sub = subtree(k, children, new Set([k.label]), 1);
    const add = li();
    add.append(needsKey(button("New key under " + k.label, () => openNewKey(k.label), "add-under"), k.label));
    sub.append(add);
    item.append(sub);
    return item;
  }));
  if (!held) {
    $("tree-note").hidden = false;
    $("tree-note").textContent = "Checking the relays for which key acts for which…";
  }
}

function subtree(k, children, seen, depth) {
  const ul = el("ul");
  for (const c of children[k.label] || []) {
    if (seen.has(c.key.label) || depth > 4) continue;
    const item = li();
    item.append(nodeRow(c.key, c.grant, c.also));
    const next = subtree(c.key, children, new Set([...seen, c.key.label]), depth + 1);
    if (next.children.length) item.append(next);
    ul.append(item);
  }
  // Grants this key holds from keys elsewhere.
  for (const g of (held && held[k.label]) || []) {
    if (g.from_label) continue;
    const item = li();
    const row = el("div", null, "node held");
    row.append(span("holds from " + keyName(null, g.from) + ": " + (g.label || g.capabilities.join(", ") || "nothing left")), grantChip(g, treeMissing));
    item.append(row);
    ul.append(item);
  }
  return ul;
}

function nodeRow(k, g, also) {
  const row = el("div", null, "node");
  const name = button(k.label, () => actAs(k.label), "name");
  if (k.label === state.acting) name.setAttribute("aria-current", "true");
  name.title = "Act as " + k.label;
  row.append(name);
  let meta = kindOf(k.label) + " · " + lockWord(k);
  if (g) {
    meta = g.label || g.capabilities.join(", ");
    const left = daysLeft(g.not_after);
    if (!g.expired && left >= 0) meta += ", " + left + " days";
  }
  row.append(span(meta, "meta"));
  if (g) row.append(grantChip(g, treeMissing));
  if (also && also.length) {
    const chip = span("also acts for " + also.map((p) => p.label).join(", "), "chip mute");
    chip.title = also.map((p) => p.label + ": " + (p.grant.label || p.grant.capabilities.join(", "))).join("\n");
    row.append(chip);
  }
  const n = alertsFor(k);
  if (n) row.append(span(n + " alert" + (n > 1 ? "s" : ""), "chip bad"));
  return row;
}

// ---- Grants of the acting key ----

let grantData = { up: [], down: [] };
const grantsOf = {}; // npub -> the grants last fetched for that key
let grantAsk = 0;    // the newest request; an older one's answer is dropped

// showKnownGrants shows what was last fetched for the acting key, or
// says it's being fetched.
function showKnownGrants() {
  grantData = grantsOf[state.npub || ""] || { up: [], down: [] };
  renderGrants();
  if (grantsOf[state.npub || ""]) return;
  $("grant-none").textContent = "Asking the relays…";
  fill($("grant-up"), [li("Asking the relays…", "muted")]);
}

async function refreshGrants() {
  if (!state || !state.exists) return;
  const btn = $("grants-refresh");
  const ask = ++grantAsk;
  btn.disabled = true;
  btn.textContent = "Refreshing…";
  try {
    const d = await api("/api/grants");
    grantsOf[d.npub] = d;
    if (ask !== grantAsk || d.npub !== (state.npub || "")) return;
    grantData = d;
    renderGrants();
  } catch (e) {
    if (ask !== grantAsk) return;
    fill($("grant-rows"), []);
    $("grant-none").hidden = false;
    $("grant-none").textContent = "Couldn't fetch: " + e.message;
    fill($("grant-up"), []);
  } finally {
    if (ask === grantAsk) {
      btn.disabled = false;
      btn.textContent = "Refresh";
    }
  }
}

function renderGrants() {
  const rows = [];
  const walk = (gs, parent) => gs.forEach((g) => {
    rows.push(grantRow(g, parent));
    walk(g.next || [], g);
  });
  walk(grantData.down, null);
  fill($("grant-rows"), rows);
  $("grant-none").hidden = rows.length > 0;
  $("grant-missing").textContent = noAnswer(grantData.missing);
  $("grant-missing").hidden = !$("grant-missing").textContent;
  document.querySelector("#grants .scroll").hidden = rows.length === 0;
  $("grant-none").textContent = "None yet. Make a key under it, or give a grant to a key elsewhere.";
  fill($("grant-up"), grantData.up.length ? grantData.up.map((g) => heldItem(g)) : [li("None. It speaks only for itself.", "muted")]);
}

function grantRow(g, parent) {
  const tr = el("tr");
  const from = keyName(g.from_label, g.from), to = keyName(g.to_label, g.to);
  const key = el("td");
  key.style.paddingLeft = (8 + 18 * (g.depth - 1)) + "px";
  key.append(el("strong", to), span(parent ? "given by " + from : (g.to_label ? "on this computer" : short(g.to)), "sub"));
  const may = el("td");
  g.capabilities.forEach((c, i) => {
    const line = el("div");
    if (g.partly[i]) line.append(el("s", c), span(" withdrawn", "sub"));
    else line.textContent = c;
    may.append(line);
  });
  if (g.label) may.append(span("“" + g.label + "”", "sub"));
  if (parent && !parent.onward) may.append(span("Doesn't count for " + keyName(parent.from_label, parent.from) +
    ": the grant above doesn't allow granting further.", "sub bad"));
  const win = el("td", null, "window");
  const start = Date.parse(g.not_before), end = Date.parse(g.not_after);
  const used = Math.max(0, Math.min(1, (Date.now() - start) / (end - start)));
  const bar = el("div", null, "bar");
  const fillBar = el("span");
  fillBar.style.width = Math.round(used * 100) + "%";
  bar.append(fillBar);
  const left = daysLeft(g.not_after);
  win.append(bar, span("until " + g.not_after.slice(0, 10) + (left >= 0 ? " · " + left + " days left" : ""), "sub"));
  const st = el("td");
  st.append(grantChip(g, grantData.missing));
  if (g.stamping && !g.withdrawn && !g.expired) st.append(span("timestamp confirms in a few hours", "sub"));
  const acts = el("td", null, "actions");
  if (g.can_withdraw) {
    acts.append(needsKey(button("Withdraw", () => grantAction("/api/grant/withdraw", { id: g.id },
      "Withdraw " + from + "'s grant to " + to + ", signed as " + state.acting + "?\n\nAnything signed under it after " +
      "the withdrawal stops counting" + (g.depth > 1 ? " on this branch." : ".")), "danger small"), state.acting));
    acts.append(needsKey(button("Withdraw since a block…", () => withdrawSince(g, from, to), "danger small"), state.acting));
    const live = g.capabilities.filter((_, i) => !g.partly[i]);
    if (live.length > 1) {
      const one = el("details", null, "one");
      one.append(el("summary", "Withdraw one"));
      g.capabilities.forEach((c, i) => g.partly[i] || one.append(needsKey(button(c, () =>
        grantAction("/api/grant/withdraw", { id: g.id, can: [capText(g.caps[i])] },
          "Withdraw only “" + c + "”, signed as " + state.acting + "?"), "quiet small"), state.acting)));
      acts.append(one);
    }
  }
  tr.append(key, may, win, st, acts);
  return tr;
}

// heldItem shows a grant the acting key holds, and the chain above it.
function heldItem(g) {
  const item = li();
  const from = keyName(g.from_label, g.from), to = keyName(g.to_label, g.to);
  const head = el("div", null, "row");
  head.append(el("strong", from + " → " + to), grantChip(g, grantData.missing));
  const meta = el("div", (g.label ? "“" + g.label + "” · " : "") + "until " + g.not_after.slice(0, 10), "muted small");
  const caps = el("ul", null, "caps");
  fill(caps, g.capabilities.map((c, i) => g.partly[i] ? li("withdrawn: " + c, "muted") : li("may: " + c)));
  const acts = el("div", null, "row");
  if (g.can_accept) {
    acts.append(needsKey(button("Accept as " + state.acting, () => grantAction("/api/grant/accept", { id: g.id },
      "Accept this grant, signed as " + state.acting + "? It then acts for " + from + " within it.")), state.acting));
  }
  if (g.can_withdraw && g.to === state.npub) {
    acts.append(needsKey(button("Give up", () => grantAction("/api/grant/withdraw", { id: g.id },
      "Give up this grant, signed as " + state.acting + "? It won't act for " + from + " under it any more."), "danger small"), state.acting));
  }
  item.append(head, meta, caps, acts);
  if (g.next && g.next.length) {
    const sub = el("ul");
    fill(sub, g.next.map((n) => {
      const x = heldItem(n);
      if (!n.onward) x.append(span("This grant doesn't let " + keyName(n.to_label, n.to) +
        " grant further, so the grant below doesn't count for " + keyName(n.from_label, n.from) + ".", "bad small"));
      return x;
    }));
    item.append(sub);
  }
  return item;
}

// capText turns a capability back into NAME:field=value,... form.
function capText(c) {
  const w = c.where || {};
  const keys = Object.keys(w).sort();
  return keys.length ? c.can + ":" + keys.map((k) => k + "=" + w[k]).join(",") : c.can;
}

function published(what, pv) {
  let t = what + " " + pv.id.slice(0, 16) + "… sent to " + pv.accepted + " relay(s)";
  t += pv.stamped ? "; timestamp requested." : "; NOT timestamped (" + (pv.stamp_error || "unknown") + "), retry with persona ots stamp.";
  return li(t, pv.stamped ? "ok" : "bad");
}

// withdrawSince withdraws a grant the acting key gave as compromised
// since a Bitcoin block (D004): what was signed under it from that block
// on stops counting, even before the withdrawal. The app suggests the
// block from what the grantee signed that this computer didn't.
async function withdrawSince(g, from, to) {
  let r;
  try {
    r = await api("/api/grant/since", { id: g.id });
  } catch (e) {
    showError(e.message);
    return;
  }
  const lines = r.foreign.slice(0, 8).map((m) => "  " + (m.height ? "block " + m.height : "not timestamped yet") +
    " · " + m.claim_type.split(".").pop() + " · " + m.event_id.slice(0, 12) + "…");
  const seen = r.foreign.length
    ? "Signed with " + to + "'s key, not on this computer (" + r.foreign.length + "):\n" + lines.join("\n") +
      (r.foreign.length > 8 ? "\n  …" : "") + "\n\n"
    : "Nothing signed with " + to + "'s key elsewhere was found.\n\n";
  const answer = window.prompt(seen + "Compromised since which Bitcoin block? Everything signed under this grant " +
    "(and grants below it) from that block on stops counting, what you signed with it included." +
    (r.suggest ? " Suggested: " + r.suggest + "." : ""), r.suggest ? String(r.suggest) : "");
  if (answer === null) return;
  const n = Number(answer.trim());
  if (!Number.isInteger(n) || n < 1) {
    showError("A block height is a whole number, 1 or more.");
    return;
  }
  grantAction("/api/grant/withdraw", { id: g.id, since: n },
    "Withdraw " + from + "'s grant to " + to + " since block " + n + ", signed as " + state.acting + "?\n\n" +
    "Re-sign what you want kept with another key.");
}

async function grantAction(path, body, question) {
  if (!window.confirm(question)) return;
  const list = $("grant-results");
  fill(list, [li("Signing and publishing…", "muted")]);
  try {
    const r = await api(path, body);
    showError("");
    fill(list, ["grant", "accept", "withdraw"].filter((k) => r[k]).map((k) => published(k, r[k])));
    setTimeout(() => { refreshGrants(); refreshTree(); }, 1500);
  } catch (e) {
    fill(list, []);
    showError(e.message);
  }
}

// ---- What a key may do: the form the dialogs share ----

const RELEASE = "org.cinderapps.hearth.software.release";
const GRANT_ON = "network.solemn.core.grant";

function capsForm(box, prefix) {
  const id = (s) => prefix + "-" + s;
  box.replaceChildren();
  const rel = el("label", null, "check");
  const relBox = el("input"); relBox.type = "checkbox"; relBox.id = id("rel"); relBox.checked = true;
  const app = el("input"); app.type = "text"; app.id = id("app"); app.placeholder = "persona"; app.spellcheck = false;
  app.setAttribute("aria-label", "App");
  rel.append(relBox, document.createTextNode(" Sign releases of app "), app);
  const onward = el("label", null, "check");
  const onBox = el("input"); onBox.type = "checkbox"; onBox.id = id("on");
  onward.append(onBox, document.createTextNode(" Grant that on to another key (a CI runner, say)"));
  const other = el("label", null, "check");
  const otherBox = el("input"); otherBox.type = "checkbox"; otherBox.id = id("other");
  other.append(otherBox, document.createTextNode(" Something else (a claim type or permission name)"));
  const text = el("textarea"); text.rows = 2; text.spellcheck = false; text.hidden = true; text.id = id("text");
  text.placeholder = "one per line, optionally narrowed as NAME:field=value,…";
  text.setAttribute("aria-label", "Other permissions");
  otherBox.addEventListener("change", () => { text.hidden = !otherBox.checked; });
  relBox.addEventListener("change", () => { app.disabled = !relBox.checked; });
  const more = el("div", null, "fields");
  const forL = el("label", "For ");
  const days = el("select"); days.id = id("days");
  [["30", "30 days"], ["90", "90 days"], ["366", "1 year (the most)"]].forEach(([v, t]) => {
    const o = el("option", t); o.value = v; days.append(o);
  });
  days.value = "90";
  forL.append(days);
  const nameL = el("label", "Name readers see ", "grow-field");
  const name = el("input"); name.maxLength = 64; name.autocomplete = "off"; name.placeholder = "persona release builds";
  nameL.append(name);
  more.append(forL, nameL);
  box.append(rel, onward, other, text, more,
    el("p", "Never possible: revoking a key, naming a successor, recovery.", "muted small"));
  return {
    get() {
      const can = [];
      if (relBox.checked) {
        const a = app.value.trim();
        if (!a) throw new Error("Name the app it may sign releases of.");
        can.push(RELEASE + ":app=" + a);
      }
      if (onBox.checked) can.push(GRANT_ON);
      if (otherBox.checked) can.push(...text.value.split("\n").map((x) => x.trim()).filter(Boolean));
      if (!can.length) throw new Error("Say what the key may do: at least one permission.");
      return { can, days: Number(days.value), label: name.value.trim() };
    },
    reset() {
      app.value = ""; name.value = ""; text.value = "";
      relBox.checked = true; onBox.checked = otherBox.checked = false;
      app.disabled = false; text.hidden = true;
      days.value = "90";
      days.querySelectorAll("option[data-asked]").forEach((o) => o.remove());
    },
    // set fills in what another device asked for. Every permission ends
    // up somewhere in sight.
    set(can, forDays, label) {
      this.reset();
      const rel = can.filter((c) => c.startsWith(RELEASE + ":app=") && !c.includes(","));
      const rest = can.filter((c) => c !== rel[0] && c !== GRANT_ON);
      relBox.checked = rel.length > 0;
      app.disabled = !relBox.checked;
      app.value = rel.length ? rel[0].slice((RELEASE + ":app=").length) : "";
      onBox.checked = can.includes(GRANT_ON);
      otherBox.checked = rest.length > 0;
      text.hidden = !otherBox.checked;
      text.value = rest.join("\n");
      if (![...days.options].some((o) => o.value === String(forDays))) {
        const o = el("option", forDays + " days"); o.value = String(forDays); o.dataset.asked = "1"; days.append(o);
      }
      days.value = String(forDays);
      name.value = label;
    },
  };
}

// ---- Making a key ----

const nkCaps = capsForm($("nk-caps"), "nk");
let nkAbort = null, nkReady = false;

// openNewKey opens the dialog for a key under the key labelled under,
// or ("") a key of its own.
function openNewKey(under) {
  const none = el("option", "nothing: a key of its own");
  none.value = "";
  fill($("nk-under"), [none, ...state.keys.map((k) => {
    const o = el("option", k.label + (k.unlocked ? "" : " (" + lockWord(k) + ")"));
    o.value = k.label;
    return o;
  }), ...otherKeys().map((k) => {
    const o = el("option", k.name + " (ask there)");
    o.value = "ask:" + k.npub;
    return o;
  })]);
  $("nk-under").value = under || "";
  $("nk-label").value = "";
  $("nk-pass").value = $("nk-pass2").value = "";
  nkCaps.reset();
  document.querySelector("input[name=nk-pp][value=same]").checked = true;
  updateNewKey();
  $("newkey-dlg").showModal();
  $("nk-label").focus();
  startMix();
}

// What the new key goes under: a key here, or (asked) one on another device.
function nkParent() { return $("nk-under").value.startsWith("ask:") ? "" : $("nk-under").value; }
function nkAsk() { return $("nk-under").value.startsWith("ask:") ? $("nk-under").value.slice(4) : ""; }

// nkSameAs is the key here whose passphrase the new one may share.
function nkSameAs() {
  const local = state.keys.filter((k) => !k.signer).map((k) => k.label);
  return [nkParent(), "main"].find((l) => local.includes(l)) || local[0] || "";
}

function updateNewKey() {
  const parent = nkParent();
  const asked = nkAsk(), askedName = deviceNames[asked];
  const utility = parent !== "" || asked !== "";
  const sameAs = nkSameAs();
  // No key here has a passphrase to share: the new one gets its own.
  document.querySelector("input[name=nk-pp][value=same]").disabled = !sameAs;
  if (!sameAs) document.querySelector("input[name=nk-pp][value=own]").checked = true;
  $("newkey-title").textContent = asked ? "New key for " + askedName : utility ? "New key under " + parent : "New identity";
  $("newkey-intro").textContent = asked
    ? "A key of this computer's own that may act for " + askedName + ", so that key isn't copied here. You give the grant " +
      "on the other device; the new key accepts it here by itself, if it gives no more than you ask for."
    : utility
    ? "A key that may act for " + parent + " for named purposes and a limited time, such as a build machine's key. Making it gives the grant too."
    : "An identity speaks for a person or an organisation: a company, a project, a pseudonym. It can give grants of its own. To put it under another key later, give it a grant.";
  $("nk-caps-step").hidden = !utility;
  $("nk-same-text").textContent = !sameAs ? "Shared with another key here (none has one)" : "The same as " + sameAs + " (one passphrase unlocks both)";
  const own = document.querySelector("input[name=nk-pp]:checked").value === "own";
  $("nk-pass-label").textContent = own ? "Passphrase" : sameAs + "'s passphrase";
  $("nk-pass").autocomplete = own ? "new-password" : "current-password";
  $("nk-pass2-wrap").hidden = !own;
  $("nk-pass2").required = own;
  const submit = $("nk-submit");
  submit.disabled = !nkReady;
  submit.textContent = !nkReady ? "Move in the box first" : asked ? "Make key and ask for the grant" : utility ? "Make key and sign the grant as " + parent : "Make identity";
}

// startMix collects movement in the dialog's box from the moment it
// opens; making the key uses it up.
async function startMix() {
  if (nkAbort) nkAbort.abort();
  const ctl = new AbortController();
  nkAbort = ctl;
  nkReady = false;
  const box = $("nk-mix"), bar = $("nk-bar");
  box.classList.remove("done");
  bar.value = 0;
  box.firstChild.textContent = "Move your mouse (or finger) around in here, freely, until the bar is full. ";
  updateNewKey();
  try {
    const { token } = await api("/api/mix/start", {});
    let last = null;
    const send = async (batch) => {
      const res = await fetch("/api/mix", { method: "POST", body: JSON.stringify(batch),
        headers: { "Content-Type": "application/json", "X-Persona": "1", "X-Seedmix-Token": token } });
      if (res.ok) last = await res.json();
      return res;
    };
    for (;;) {
      await window.seedmix.collect(box, { send, signal: ctl.signal,
        onProgress: (p) => { bar.value = Math.max(bar.value, p * 0.95); } });
      if (last && last.ready) break;
      box.firstChild.textContent = ((last && last.why) || "Almost: keep moving a little longer.") + " ";
    }
    if (ctl !== nkAbort) return;
    bar.value = 1;
    nkReady = true;
    box.classList.add("done");
    box.firstChild.textContent = "Enough movement. ";
    updateNewKey();
  } catch (e) {
    if (!ctl.signal.aborted) showError(e.message);
  }
}

function closeNewKey() {
  if (nkAbort) { nkAbort.abort(); nkAbort = null; }
  $("newkey-dlg").close();
}

on("nk-under", "change", updateNewKey);
document.querySelectorAll("input[name=nk-pp]").forEach((r) => r.addEventListener("change", updateNewKey));
on("nk-cancel", "click", closeNewKey);
on("newkey-dlg", "cancel", (ev) => { ev.preventDefault(); closeNewKey(); });
on("new-identity", "click", () => openNewKey(""));

on("newkey-form", "submit", async (ev) => {
  ev.preventDefault();
  const own = document.querySelector("input[name=nk-pp]:checked").value === "own";
  const pass = $("nk-pass").value;
  if (own && pass !== $("nk-pass2").value) { showDlgError("The two passphrases differ."); return; }
  const under = nkParent(), ask = nkAsk();
  const body = { label: $("nk-label").value.trim(), passphrase: pass };
  if (!own) body.same_as = nkSameAs();
  try {
    if (under) { body.under = under; body.grant = nkCaps.get(); }
    if (ask) { body.ask = ask; body.grant = nkCaps.get(); }
  } catch (e) { showDlgError(e.message); return; }
  const submit = $("nk-submit");
  submit.disabled = true;
  submit.textContent = ask ? "Making the key…" : under ? "Making the key and signing its grant…" : "Making the identity…";
  try {
    const st = await api("/api/keys/new", body);
    nkAbort = null;
    $("newkey-dlg").close();
    $("nk-pass").value = $("nk-pass2").value = "";
    showError("");
    render(st);
    held = null;
    refreshTree();
    refreshGrants();
  } catch (e) {
    showDlgError(e.message);
    // A refused request keeps the movement; a made key used it up.
    await refreshState();
    if (state.keys.some((k) => k.label === body.label)) { closeNewKey(); showError(e.message); refreshTree(); refreshGrants(); return; }
    updateNewKey();
  }
});

function showDlgError(msg) {
  let p = document.querySelector("#newkey-form .dlg-error");
  if (!p) {
    p = el("p", null, "bad dlg-error");
    p.setAttribute("role", "alert");
    $("newkey-form").querySelector(".dlg-actions").before(p);
  }
  p.textContent = msg;
}

$("newkey-dlg").addEventListener("close", () => {
  const p = document.querySelector("#newkey-form .dlg-error");
  if (p) p.remove();
});

// ---- Giving a grant ----

const grantCaps = capsForm($("grant-caps"), "gc");

let answering = null; // the other device's request the dialog answers

function openGrant(q) {
  answering = q;
  $("grant-to").value = q ? q.npub : "";
  $("grant-to").readOnly = !!q;
  grantCaps.reset();
  if (q) grantCaps.set(q.can, q.days, q.name);
  $("grant-asked").hidden = !q;
  $("grant-asked").textContent = q ? q.device + " asked for this, for its key " + q.label + ". Compare the key below with the one shown there. You can give less than it asks for; more has to be accepted there by hand." : "";
  $("grant-submit").textContent = "Sign as " + state.acting;
  $("grant-dlg").showModal();
  (q ? $("grant-cancel") : $("grant-to")).focus();
}
on("give", "click", () => openGrant(null));
on("grant-cancel", "click", () => $("grant-dlg").close());

on("grant-form", "submit", async (ev) => {
  ev.preventDefault();
  let v;
  try { v = grantCaps.get(); } catch (e) { window.alert(e.message); return; }
  const submit = $("grant-submit");
  submit.disabled = true;
  const list = $("grant-results");
  try {
    const r = await api("/api/grant", { to: $("grant-to").value.trim(), can: v.can, days: v.days, label: v.label,
      request: answering ? answering.ref : "" });
    if (answering) refreshState();
    $("grant-dlg").close();
    showError("");
    fill(list, ["grant", "accept"].filter((k) => r[k]).map((k) => published(k, r[k])));
    setTimeout(() => { refreshGrants(); refreshTree(); }, 1500);
  } catch (e) {
    window.alert(e.message);
  } finally {
    submit.disabled = false;
  }
});

// ---- Asking another of your devices for a grant, and answering ----

// otherKeys are the keys your other devices hold that aren't here.
function otherKeys() {
  const here = state.keys.map((k) => k.npub);
  return Object.keys(deviceNames).filter((n) => !here.includes(n)).map((npub) => ({ npub, name: deviceNames[npub] }))
    .sort((a, b) => a.name < b.name ? -1 : 1);
}

function wants(q) {
  const ul = el("ul", null, "caps");
  fill(ul, q.can.map((c) => li("may: " + c)));
  return ul;
}

let asksSeen = "";
function renderAsks(st) {
  $("ask-open").hidden = !otherKeys().length || !st.npub;
  const now = JSON.stringify([st.asking, st.asked, st.sharing, st.keys]);
  if (now === asksSeen) return; // don't move buttons about under the mouse
  const before = asksSeen ? JSON.parse(asksSeen)[1].map((q) => q.id) : [];
  asksSeen = now;
  $("asks").hidden = !st.asking.length;
  fill($("ask-list"), st.asking.map((q) => {
    const item = li();
    item.append(el("strong", q.device), " asks " + q.from + " for a grant to its key " + q.label + ", for " + q.days + " days, " + ago(q.made) + ":",
      wants(q), el("code", q.npub, "wide"),
      button("Look at the grant…", () => reviewAsk(q)),
      button("Decline", () => askAction("/api/devices/decline", { ref: q.ref }), "quiet small"));
    return item;
  }));
  $("asked").hidden = !st.asked.length;
  fill($("asked-list"), st.asked.map((q) => {
    const item = li();
    item.append(el("strong", q.label), " asks for a grant from " + q.from + ", " + ago(q.made) + ".", wants(q), el("code", q.npub, "wide"),
      el("div", askedText(q, st), q.declined || q.state === "differs" ? "bad" : "muted"));
    if (q.state === "differs" || q.state === "signer") item.append(button("Look at it", () => actAs(q.label)));
    item.append(button("Stop asking", () => askAction("/api/devices/unask", { id: q.id }), "quiet small"));
    return item;
  }));
  if (before.some((id) => !st.asked.some((q) => q.id === id))) { refreshGrants(); refreshTree(); } // answered
}

function askedText(q, st) {
  if (q.state === "locked") return "The grant is given. Unlock " + q.label + " and it's accepted.";
  if (q.state === "signer") return "The grant is given. Accept it under \"Grants held by " + q.label + "\": notevault then asks you.";
  if (q.state === "differs") return "A grant came, but it isn't what you asked for: " + q.why + ". Look under \"Grants held by " + q.label + "\", and accept it there if you want it.";
  if (q.declined) return q.declined + " says you declined it there.";
  if (q.why) return "Still waiting: " + q.why;
  return st.sharing ? "Sent through cindertunnel. Open persona on the other device and give it there."
    : "To send it: ⋮, \"Your devices\", save this device's records and read them on the other device. The grant comes back by itself.";
}

async function askAction(path, body) {
  try { render(await api(path, body)); showError(""); } catch (e) { showError(e.message); }
}

// reviewAsk opens the grant dialog filled in, as the key that's asked.
async function reviewAsk(q) {
  await actAs(q.from);
  if (state.acting !== q.from) return;
  if (!state.unlocked) {
    const k = state.keys.find((x) => x.label === q.from) || {};
    showError(k.signer ? signerNote(k) : "Unlock " + q.from + " first: it signs the grant.");
    if (k.signer) return;
    $("unlock-pass").focus();
    return;
  }
  openGrant(q);
}

const askCaps = capsForm($("ask-caps"), "ak");
on("ask-open", "click", () => {
  fill($("ask-from"), otherKeys().map((k) => {
    const o = el("option", k.name);
    o.value = k.npub;
    return o;
  }));
  askCaps.reset();
  $("ask-error").hidden = true;
  $("ask-dlg").showModal();
  $("ask-from").focus();
});
on("ask-cancel", "click", () => $("ask-dlg").close());
on("ask-form", "submit", async (ev) => {
  ev.preventDefault();
  try {
    const v = askCaps.get();
    render(await api("/api/devices/ask", { label: state.acting, from: $("ask-from").value, can: v.can, days: v.days, name: v.label }));
    $("ask-dlg").close();
    showError("");
    window.scrollTo(0, 0);
  } catch (e) {
    $("ask-error").textContent = e.message;
    $("ask-error").hidden = false;
  }
});

// ---- Views ----

function showView() {
  const v = location.hash.slice(1);
  $("view-key").hidden = v === "sites" || v === "verify";
  $("view-sites").hidden = v !== "sites";
  $("view-verify").hidden = v !== "verify";
}
window.addEventListener("hashchange", () => { showView(); window.scrollTo(0, 0); });
document.querySelectorAll("a.back").forEach((a) => a.addEventListener("click", (ev) => {
  ev.preventDefault();
  history.pushState(null, "", location.pathname);
  showView();
}));

// ---- Unlock, lock, watch, publish, events ----

on("unlock-form", "submit", async (ev) => {
  ev.preventDefault();
  const btn = $("unlock-form").querySelector("button");
  btn.disabled = true;
  btn.textContent = "Unlocking…";
  try {
    render(await api("/api/unlock", { passphrase: $("unlock-pass").value }));
    showError("");
    refreshEvents();
    refreshGrants();
    refreshTree();
  } catch (e) { showError(e.message); }
  btn.disabled = false;
  btn.textContent = "Unlock";
  $("unlock-pass").value = "";
});

on("lock", "click", async () => {
  try { await api("/api/lock", {}); } catch (e) { showError(e.message); }
  refreshState();
});

on("more-btn", "click", () => {
  const open = $("more").hidden;
  $("more").hidden = !open;
  $("more-btn").setAttribute("aria-expanded", String(open));
  if (open) refreshEvents();
});

on("copy", "click", () => { navigator.clipboard.writeText($("npub").textContent); });

on("check", "click", async () => {
  $("check").disabled = true;
  $("watch-status").textContent = "Checking…";
  try { render(await api("/api/check", {})); } catch (e) { showError(e.message); }
  $("check").disabled = false;
});

on("refresh", "click", refreshEvents);
on("grants-refresh", "click", () => { refreshGrants(); refreshTree(); });

on("asking", "click", () => {
  const box = $("requests");
  box.scrollIntoView({ block: "start", behavior: "smooth" });
  box.focus({ preventScroll: true });
});

let eventAsk = 0; // as grantAsk

async function refreshEvents() {
  if (!state || !state.exists || $("more").hidden) return;
  const btn = $("refresh");
  const ask = ++eventAsk;
  btn.disabled = true;
  try {
    const data = await api("/api/events");
    if (ask !== eventAsk || data.npub !== (state.npub || "")) return;
    fill($("event-list"), data.events.length ? data.events.map((e) => {
      const item = li();
      const head = el("div", "kind " + e.kind + " · " + new Date(e.created_at * 1000).toLocaleString() + " · " + e.id.slice(0, 16) + "…", "muted small");
      const body = el("div", e.content || JSON.stringify(e.tags), "content-text");
      item.append(head, body);
      return item;
    }) : [li("No events found yet.", "muted")]);
  } catch (e) {
    if (ask === eventAsk) fill($("event-list"), [li("Couldn't fetch: " + e.message, "bad")]);
  } finally {
    if (ask === eventAsk) btn.disabled = false;
  }
}

on("publish-form", "submit", async (ev) => {
  ev.preventDefault();
  let evt;
  try { evt = JSON.parse($("event").value); } catch (e) { showError("That isn't valid JSON: " + e.message); return; }
  const list = $("publish-results");
  fill(list, [li("Publishing…", "muted")]);
  try {
    const data = await api("/api/publish", { event: evt });
    showError("");
    fill(list, [li("Event " + data.event.id)].concat(data.results.map((r) =>
      li((r.ok ? "ok  " : "failed  ") + r.relay + (r.error ? ": " + r.error : ""), r.ok ? "ok" : "bad"))));
    setTimeout(refreshEvents, 1500);
  } catch (e) {
    fill(list, []);
    showError(e.message);
  }
});

// ---- The first key ----

// movement collects movement in box before the first key is made.
async function movement(boxId, barId) {
  const box = $(boxId), bar = $(barId);
  const intro = box.textContent;
  box.hidden = bar.hidden = false;
  bar.value = 0;
  box.scrollIntoView({ block: "center", behavior: "smooth" });
  try {
    const { token } = await api("/api/mix/start", {});
    let last = null;
    const send = async (batch) => {
      const res = await fetch("/api/mix", { method: "POST", body: JSON.stringify(batch),
        headers: { "Content-Type": "application/json", "X-Persona": "1", "X-Seedmix-Token": token } });
      if (res.ok) last = await res.json();
      return res;
    };
    for (;;) {
      await window.seedmix.collect(box, { send, onProgress: (p) => { bar.value = Math.max(bar.value, p * 0.95); } });
      if (last && last.ready) break;
      box.textContent = (last && last.why) || "Almost: keep moving a little longer.";
    }
    bar.value = 1;
  } finally {
    box.hidden = bar.hidden = true;
    box.textContent = intro;
  }
}

on("create-form", "submit", async (ev) => {
  ev.preventDefault();
  const a = $("create-pass").value, b = $("create-pass2").value;
  if (a !== b) { showError("The two passphrases differ."); return; }
  try {
    await movement("create-mix", "create-bar");
    render(await api("/api/create", { passphrase: a }));
    showError("");
    $("create-pass").value = $("create-pass2").value = "";
    refreshTree();
    refreshGrants();
  } catch (e) { showError(e.message); }
});

// ---- A key as text, for a vault ----

function exError(msg) { $("ex-error").textContent = msg || ""; $("ex-error").hidden = !msg; }

function exportClose() {
  $("ex-text").value = $("ex-pass").value = $("ex-new1").value = $("ex-new2").value = "";
  $("export-dlg").close();
}

on("export-text", "click", () => {
  $("ex-label").textContent = state.acting;
  document.querySelectorAll(".ex-name").forEach((n) => { n.textContent = state.acting; });
  $("ex-ask").hidden = false;
  $("ex-show").hidden = $("ex-copy").hidden = true;
  $("ex-submit").hidden = false;
  exError("");
  $("export-dlg").showModal();
});
document.querySelectorAll("input[name=ex-pp]").forEach((r) => r.addEventListener("change", () => {
  $("ex-new").hidden = document.querySelector("input[name=ex-pp]:checked").value === "keep";
}));
on("ex-close", "click", exportClose);
on("export-dlg", "cancel", (ev) => { ev.preventDefault(); exportClose(); });
on("ex-copy", "click", () => { navigator.clipboard.writeText($("ex-text").value); $("ex-copy").textContent = "Copied"; });
on("export-form", "submit", async (ev) => {
  ev.preventDefault();
  const keep = document.querySelector("input[name=ex-pp]:checked").value === "keep";
  const body = { label: state.acting, passphrase: $("ex-pass").value };
  if (!keep) {
    if ($("ex-new1").value.length < 8) { exError("Use a passphrase of at least 8 characters."); return; }
    if ($("ex-new1").value !== $("ex-new2").value) { exError("The two passphrases differ."); return; }
    body.new_passphrase = $("ex-new1").value;
  }
  $("ex-submit").disabled = true;
  $("ex-submit").textContent = "Encrypting…";
  try {
    const r = await api("/api/keys/export-text", body);
    exError("");
    $("ex-pass").value = $("ex-new1").value = $("ex-new2").value = "";
    $("ex-text").value = r.text;
    $("ex-ask").hidden = $("ex-submit").hidden = true;
    $("ex-show").hidden = $("ex-copy").hidden = false;
    $("ex-copy").textContent = "Copy";
  } catch (e) {
    exError(e.message);
  } finally {
    $("ex-submit").disabled = false;
    $("ex-submit").textContent = "Export";
  }
});

function imError(msg) { $("im-error").textContent = msg || ""; $("im-error").hidden = !msg; }

function importOpen(first) {
  $("im-name").hidden = first;
  $("im-label").required = !first;
  $("import-title").textContent = first ? "Import your key from text" : "Import a key from text";
  imError("");
  $("import-dlg").showModal();
}
function importClose() {
  $("im-text").value = $("im-pass").value = "";
  $("import-dlg").close();
}
on("import-text", "click", () => importOpen(false));
on("import-first", "click", () => importOpen(true));
on("im-cancel", "click", importClose);
on("import-dlg", "cancel", (ev) => { ev.preventDefault(); importClose(); });
on("import-form", "submit", async (ev) => {
  ev.preventDefault();
  $("im-submit").disabled = true;
  $("im-submit").textContent = "Importing…";
  try {
    const st = await api("/api/keys/import-text", { text: $("im-text").value, label: $("im-label").value.trim(),
      passphrase: $("im-pass").value });
    importClose();
    $("im-label").value = "";
    showError("");
    render(st);
    refreshTree();
    refreshGrants();
  } catch (e) {
    imError(e.message);
  } finally {
    $("im-submit").disabled = false;
    $("im-submit").textContent = "Import";
  }
});

// ---- Verify a download ----

async function sha256Hex(file) {
  const buf = await crypto.subtle.digest("SHA-256", await file.arrayBuffer());
  return Array.from(new Uint8Array(buf), (b) => b.toString(16).padStart(2, "0")).join("");
}

function creatorLines(r, several) {
  const lines = [li(r.app + " " + r.tag + " by " + r.creator)];
  let key = "Creator's key: " + r.key_state;
  if (r.moved_to) key += " (moved to " + r.moved_to + ")";
  lines.push(li(key));
  if (!several) lines.push(li("Files checked: " + r.file_count));
  r.signed.forEach((s) => {
    const label = s.pending ? "Signed release (waiting for its timestamp): "
      : !s.valid ? "Signed release (doesn't count): " : s.match ? "Signed release (matches): " : "Signed release (your files differ): ";
    let t = label + s.why;
    if (!s.match) t += "; files that don't match: " + s.mismatch.join(", ");
    t += " · commit " + s.commit.slice(0, 12);
    if (s.source) t += " · source " + s.source;
    lines.push(li(t, s.valid && s.match ? "ok" : "bad"));
  });
  if (!r.rebuilds.length) {
    lines.push(li("Rebuilds: nobody has attested rebuilding these files yet.", "muted"));
  } else {
    // Grouped by the identity each attester answers to (its grants):
    // five build machines of one person are one group of five.
    const groups = {};
    r.rebuilds.forEach((b) => { (groups[b.root] = groups[b.root] || []).push(b); });
    const n = Object.keys(groups).length;
    lines.push(li("Reproduced by " + r.agreeing + " attester(s), answering to " + n + " identit" + (n === 1 ? "y" : "ies") +
      ". You decide whose word counts:"));
    for (const [root, bs] of Object.entries(groups)) {
      const name = bs[0].root_label ? bs[0].root_label + " (yours)" : root;
      if (bs.length > 1 || bs[0].attester !== root) lines.push(li(name + ": " + bs.length + " attester(s)"));
      bs.forEach((b) => lines.push(li((bs.length > 1 || b.attester !== root ? "  " : "") + (b.agrees ? "same — " : "DIFFERS — ") + b.attester +
        (b.agrees ? "" : " (" + b.differs.join(", ") + ")"), b.agrees ? "ok" : "bad")));
    }
  }
  r.notes.forEach((n) => lines.push(li("Note: " + n)));
  r.problems.forEach((p) => lines.push(li("Problem: " + p, "bad")));
  if (several) lines.push(li(r.ok ? "This creator: signed these files with a good key." : "This creator: not signed with a good key.", r.ok ? "ok" : "bad"));
  return lines;
}

function renderVerify(v) {
  const several = v.creators.length > 1;
  const simple = !several && v.need === 1;
  const verdict = $("verify-verdict");
  verdict.className = "verdict " + (v.ok ? "ok" : "bad");
  verdict.textContent = !v.ok ? "NOT OK: don't trust these files on the creator's word."
    : simple ? "OK: the creator signed exactly these files with a good key."
    : "OK: these files were signed as your policy asks.";
  let lines = [];
  if (several) lines.push(li("Files checked: " + v.creators[0].file_count));
  v.creators.forEach((r) => { lines = lines.concat(creatorLines(r, several)); });
  if (!simple) {
    lines.push(li("Your policy: " + v.creators.length + " creator(s) must each sign, and " + v.need +
      " different key(s). Signed by " + v.signers.length + (v.signers.length ? ": " + v.signers.join(", ") : "") + ".",
      v.ok ? "ok" : "bad"));
  }
  v.problems.forEach((p) => lines.push(li("Problem: " + p, "bad")));
  fill($("verify-lines"), lines);
  fill($("verify-limits"), v.limits.map((l) => li(l)));
  $("verify-result").hidden = false;
}

on("verify-form", "submit", async (ev) => {
  ev.preventDefault();
  const btn = $("verify-btn");
  btn.disabled = true;
  $("verify-result").hidden = true;
  try {
    const files = {};
    for (const f of $("verify-files").files) {
      if (f.name in files) throw new Error("Two files are named " + f.name + ".");
      btn.textContent = "Hashing " + f.name + "…";
      files[f.name] = await sha256Hex(f);
    }
    btn.textContent = "Checking…";
    renderVerify(await api("/api/verify-release", {
      creator: $("verify-creator").value.trim(),
      need: Number($("verify-need").value) || 1,
      app: $("verify-app").value.trim(),
      tag: $("verify-tag").value.trim(),
      files,
    }));
    showError("");
  } catch (e) {
    showError(e.message);
  } finally {
    btn.disabled = false;
    btn.textContent = "Verify";
  }
});

// ---- Websites (A022). Everything a site sends is shown with textContent. ----

let sites = { sites: [], requests: [] };

function permText(p) {
  return p.startsWith("kind:") ? "always sign kind " + p.slice(5) : "always " + p + " encryption";
}

// signsAs is the band every signing request shows: which key signs.
function signsAs(label, role, npub, verb) {
  const band = el("div", null, "band");
  band.append(span(initial(label), "avatar"));
  const t = span(verb + " ");
  t.append(el("strong", label), document.createTextNode((role ? " · " + role : "") + (npub ? " · " + short(npub) : "")));
  band.append(t);
  return band;
}

function siteItem(c) {
  const item = li();
  item.append(el("strong", c.name));
  if (c.site_named) item.append(span(" (the name the site gave itself" + (c.url ? ", " + c.url : "") + ")", "muted"));
  item.append(document.createTextNode(" signs as "), el("strong", c.identity));
  if (c.connected) {
    item.append(span(c.last_used ? " · last request " + ago(c.last_used) : " · connected", "muted"));
  } else {
    item.append(el("p", "Waiting for the site. Give it this address (it works for one site, once):", "muted"),
      el("code", c.bunker, "wide"), button("Copy", () => navigator.clipboard.writeText(c.bunker), "small quiet"));
  }
  if (c.always.length) {
    const ul = el("ul");
    c.always.forEach((perm) => {
      const row = li(permText(perm) + " ");
      row.append(button("Ask again", () => siteAction("/api/sites/remove", { id: c.id, perm }), "small quiet"));
      ul.append(row);
    });
    item.append(ul);
  }
  item.append(button("Disconnect", () => {
    if (window.confirm("Disconnect " + c.name + "? Its requests won't be answered any more.")) {
      siteAction("/api/sites/remove", { id: c.id });
    }
  }, "small danger"));
  return item;
}

function requestItem(r) {
  const item = li();
  const head = el("h3");
  head.append(el("strong", r.site), document.createTextNode(" " + r.what));
  item.append(head);
  if (r.site_named) item.append(el("p", "That's the name the site gave itself.", "muted small"));
  item.append(signsAs(r.identity, kindOf(r.identity), r.npub, r.kind !== undefined ? "Signs as" : "As"));
  if (r.warning) item.append(el("p", r.warning, "bad"));
  if (r.kind !== undefined) {
    if (r.content) item.append(el("pre", r.content));
    if (r.tags && r.tags.length) item.append(el("pre", r.tags.map((t) => JSON.stringify(t)).join("\n"), "muted"));
  }
  if (r.peer) item.append(el("p", "With: " + r.peer, "muted small"));
  const rk = state.keys.find((k) => k.label === r.identity) || {};
  if (!r.unlocked) item.append(el("p", rk.signer ? signerNote(rk) : "Unlock " + r.identity + " to approve this.", "muted"));
  else if (rk.signer) item.append(el("p", "This key is in notevault, which asks you too, unless a rule there answers. It can't name the site.", "muted small"));
  const answer = (decision) => siteAction("/api/sites/answer", { id: r.id, decision });
  const ok = button(r.kind !== undefined ? "Sign once" : "Allow once", () => answer("once"), "");
  ok.disabled = !r.unlocked;
  item.append(ok);
  if (r.can_always) {
    const always = button(r.always_for ? "Always " + r.always_for + " from this site" : "Always for this site",
      () => answer("always"), "quiet");
    always.disabled = !r.unlocked;
    item.append(always);
  }
  item.append(button("Reject", () => answer("reject"), "danger"));
  return item;
}

function renderSites() {
  const d = sites;
  fill($("site-list"), d.sites.length ? d.sites.map(siteItem) : [li("No website connected.", "muted")]);
  fill($("request-list"), d.requests.map(requestItem));
  $("requests").hidden = !d.requests.length;
  const asking = $("asking");
  asking.hidden = !d.requests.length;
  asking.textContent = d.requests.length === 1 ? "1 website asking" : d.requests.length + " websites asking";
  document.title = d.requests.length ? "(" + d.requests.length + ") persona: a website is asking" : "persona";
  $("sites-count").textContent = d.sites.length ? d.sites.length + " connected" : "";
  if (!state) return;
  const mine = d.sites.filter((c) => c.identity === state.acting);
  fill($("key-site-list"), mine.length ? mine.map((c) => {
    const item = li();
    item.append(el("strong", c.name));
    const bits = [];
    if (c.always.length) bits.push(c.always.map(permText).join(", "));
    else bits.push("asks every time");
    if (!c.connected) bits.push("waiting for the site to connect");
    else if (c.last_used) bits.push("last request " + ago(c.last_used));
    item.append(document.createTextNode(" · " + bits.join(" · ")));
    return item;
  }) : [li("None.", "muted")]);
}

let sitesShown = "";

async function refreshSites() {
  if (!state || !state.exists) return;
  try {
    const d = await api("/api/sites");
    // Don't redraw (and lose a half-made click) when nothing changed.
    const key = JSON.stringify(d);
    if (key !== sitesShown) {
      sitesShown = key;
      sites = d;
      renderSites();
    }
  } catch (_) { /* shown on the next action */ }
}

async function siteAction(path, body) {
  try {
    const d = await api(path, body);
    showError("");
    sitesShown = JSON.stringify(d);
    sites = d;
    renderSites();
    // An answer is recorded as the signing finishes, just after this reply.
    setTimeout(refreshSites, 400);
  } catch (e) {
    showError(e.message);
  }
}

on("site-new-form", "submit", async (ev) => {
  ev.preventDefault();
  await siteAction("/api/sites/new", { name: $("site-name").value.trim() });
  $("site-name").value = "";
});

on("site-connect-form", "submit", async (ev) => {
  ev.preventDefault();
  await siteAction("/api/sites/connect", { uri: $("site-uri").value.trim() });
  $("site-uri").value = "";
});

// Close the Switch menu on a click elsewhere.
document.addEventListener("click", (ev) => {
  const sw = $("switch");
  if (sw.open && !sw.contains(ev.target)) sw.open = false;
});

showView();
refreshState().then(() => { refreshDevices().catch(() => {}); refreshGrants(); refreshSites(); refreshTree(); });
setInterval(refreshSites, 2000);
setInterval(refreshState, 30000);
setInterval(refreshTree, 300000);
// Follow a request more closely, and learn of keys on other devices.
setInterval(() => { if (state && state.asked.length) refreshState(); }, 5000);
setInterval(() => { if (state && state.exists && !$("devices-dlg").open) refreshDevices().catch(() => {}); }, 60000);

// ---- Keys kept in notevault (D007) ----

let signerSeen = "";

function renderSigner(st) {
  const s = st.signer;
  const now = JSON.stringify([s, st.keys, st.acting]);
  if (now === signerSeen) return;
  const before = signerSeen ? JSON.parse(signerSeen)[1].map((k) => k.npub) : null;
  signerSeen = now;
  $("signer-status").textContent = s.asking ? "Waiting for you: open notevault on this computer and allow persona."
    : { off: "Not connected.", ok: "Connected.", locked: "Connected. notevault is locked: unlock it to use its keys.",
      stopped: "Connected, but notevault doesn't answer: is it running?",
      denied: "notevault doesn't allow persona any more. Connect again." }[s.state];
  $("signer-problem").textContent = s.problem || "";
  $("signer-problem").hidden = !s.problem;
  const idle = !s.asking && (s.state === "off" || s.state === "denied");
  $("signer-on").hidden = !idle;
  $("signer-check").hidden = idle || s.asking;
  $("signer-off").hidden = s.state === "off" && !s.asking;
  $("signer-off").textContent = s.asking ? "Cancel" : "Disconnect";
  $("signer-list-box").hidden = s.state === "off" || s.asking;
  fill($("signer-keys"), s.keys.length ? s.keys.map((k) => {
    const item = li();
    item.append(el("strong", k.name), span(" · here as " + k.label + " · " + short(k.npub), "muted"));
    if (k.here) item.append(el("div", "persona has its own copy too. To leave it only in notevault: " + k.label + ", More, \"Keep it in notevault\".", "muted small"));
    return item;
  }) : [li(s.state === "ok" ? "None yet." : "Not known now.", "muted")]);

  const mine = s.keys.some((k) => k.label === st.acting && k.here);
  $("keep-go").disabled = !mine || !st.unlocked;
  $("keep-seen").textContent = mine ? (st.unlocked ? "notevault offers it." : "notevault offers it. Unlock " + st.acting + " here first, so the two can be compared.")
    : s.state === "ok" ? "notevault doesn't offer it yet." : "Connect notevault first (⋮, \"Keys in notevault\").";
  $("keep-seen").className = mine ? "ok" : "muted";
  // Keys that just came have a place in the tree, and grants.
  if (!before || !st.keys.some((k) => !before.includes(k.npub))) return;
  refreshTree();
  refreshGrants();
  const came = st.keys.filter((k) => k.signer && !before.includes(k.npub)).map((k) => k.label);
  if (came.length) say(came.join(", ") + (came.length === 1 ? " is" : " are") + " here now, from notevault. persona can sign with " +
    (came.length === 1 ? "it" : "them") + "; notevault keeps the key" + (came.length === 1 ? "." : "s."));
}

async function signerAction(what) {
  try { render(await api("/api/signer", { do: what })); showError(""); } catch (e) { showError(e.message); }
}

function openSigner() {
  $("options").open = false;
  $("signer-dlg").showModal();
  if (state.signer.state !== "off") signerAction("check");
}
on("signer-open", "click", openSigner);
on("signer-first", "click", openSigner);
on("signer-close", "click", () => $("signer-dlg").close());
on("signer-on", "click", () => signerAction("on"));
on("signer-check", "click", () => signerAction("check"));
on("signer-off", "click", () => {
  const n = state.keys.filter((k) => k.signer).length;
  if (!state.signer.asking && !window.confirm("Disconnect notevault?" + (n ? " Its " + n + " key(s) stay on the list but can't sign until you connect again." : "") +
    " To take persona's access away for good, revoke it in notevault too.")) return;
  signerAction("off");
});
on("signer-note-btn", "click", async () => {
  const me = state.keys.find((k) => k.label === state.acting) || {};
  if (me.signer === "off" || me.signer === "denied") { openSigner(); return; }
  if (me.signer !== "gone") { signerAction("check"); return; }
  try { render(await api("/api/signer/forget", { label: me.label })); showError(""); } catch (e) { showError(e.message); }
});

on("said-close", "click", () => $("said").hidePopover());

on("keep-open", "click", () => { $("keep-error").hidden = true; $("keep-dlg").showModal(); if (state.signer.state !== "off") signerAction("check"); });
on("keep-close", "click", () => $("keep-dlg").close());
on("keep-export", "click", () => $("export-text").click());
on("keep-go", "click", async () => {
  const b = $("keep-go");
  b.disabled = true;
  try {
    const label = state.acting;
    render(await api("/api/signer/keep", { label }));
    $("keep-dlg").close();
    showError("");
    say(label + " is now only in notevault. The test signature worked, and persona's own copy is removed from this computer.");
  } catch (e) {
    $("keep-error").textContent = e.message;
    $("keep-error").hidden = false;
    b.disabled = false;
  }
});

// Follow it closely while something is awaited there.
setInterval(() => {
  if (state && (state.signer.asking || $("signer-dlg").open || $("keep-dlg").open || (state.signer.state !== "off" && state.signer.state !== "ok"))) refreshState();
}, 3000);

// ---- Your other devices ----

function renderDevices(d) {
  $("device-name").value = d.self.name;
  renderShare(d.share);
  fill($("share-keys"), d.keys.map((k) => {
    const row = el("label", undefined, "check"), box = el("input");
    box.type = "checkbox";
    box.checked = k.shared;
    box.addEventListener("change", () => deviceAction("/api/devices/leave-out", { label: k.label, shared: box.checked ? "yes" : "no" }));
    row.append(box, " " + k.label);
    return row;
  }));
  const knew = JSON.stringify(deviceNames);
  deviceNames = {};
  for (const x of d.devices) for (const k of x.keys) deviceNames[k.npub] = k.label + " on " + x.name;
  fill($("device-list"), d.devices.length ? d.devices.map((x) => {
    const item = li();
    item.append(el("strong", x.name), span(" · " + x.signed + " signed · records from " + ago(x.made) + " ", "muted"),
      button("Remove", () => {
        if (window.confirm("Remove the records from " + x.name + " on this computer? Your answers stay. If it still shares through cindertunnel, they come back with its next change.")) deviceAction("/api/devices/forget", { id: x.id });
      }, "quiet small"));
    if (x.keys.length) item.append(el("div", "Keys: " + x.keys.map((k) => k.label).join(", "), "muted small"));
    if (x.relays && x.relays.join() !== state.relays.join()) item.append(el("div", "It uses other relays: " + x.relays.join(", "), "muted small"));
    return item;
  }) : [li("No records from another device yet.", "muted")]);
  if (knew !== JSON.stringify(deviceNames)) { // show the names
    renderTree();
    if (grantsOf[state.npub || ""]) renderGrants();
  }
  $("ask-open").hidden = !otherKeys().length || !state.npub;
}

// renderShare shows sharing through cindertunnel.
let shareSeen = "";
function renderShare(sh) {
  shareSeen = JSON.stringify(sh);
  $("share-status").textContent = sh.asking ? "Waiting for you: open cindertunnel on this computer, go to Apps, and allow persona."
    : sh.on ? "On" + (sh.host ? ", hosted on this computer" : "") + "." + (sh.checked ? " Last checked " + ago(sh.checked) + "." : "")
      : "Off. If cindertunnel runs on your computers, it can carry these records between them.";
  $("share-problem").textContent = sh.problem;
  $("share-problem").hidden = !sh.problem;
  fill($("share-peers"), (sh.on ? sh.peers : []).map((p) => {
    const item = li();
    item.append(el("strong", p.name), " " + (p.state || "hasn't been reached yet"));
    if (p.problem) item.append(el("div", "Its records weren't taken: " + p.problem, "bad small"));
    return item;
  }));
  const idle = !sh.on && !sh.asking;
  $("share-host-row").hidden = $("share-host-help").hidden = $("share-on").hidden = !idle;
  $("share-now").hidden = !sh.on || sh.asking;
  $("share-off").hidden = idle;
  $("share-off").textContent = sh.asking ? "Cancel" : "Turn off";
}

async function shareAction(what) {
  try { renderShare(await api("/api/devices/share", { do: what, host: $("share-host").checked })); deviceResult(""); } catch (e) { deviceResult(e.message, true); }
}
on("share-on", "click", () => shareAction("on"));
on("share-now", "click", () => shareAction("now"));
on("share-off", "click", () => shareAction("off"));

// While the dialog is open, follow what sharing does; redraw the lists
// only when it changed something.
setInterval(async () => {
  if (!$("devices-dlg").open) return;
  try {
    const sh = await api("/api/devices/share");
    if (JSON.stringify(sh) === shareSeen) return;
    renderShare(sh);
    if (document.activeElement !== $("device-name")) await refreshDevices();
  } catch (_) { /* shown on the next action */ }
}, 2000);

async function refreshDevices() { renderDevices(await api("/api/devices")); }

function deviceResult(text, bad) {
  $("device-result").textContent = text;
  $("device-result").className = bad ? "bad" : "ok";
}

async function deviceAction(path, body, done) {
  try { renderDevices(await api(path, body)); deviceResult(done || ""); await refreshState(); } catch (e) { deviceResult(e.message, true); }
}

on("devices-open", "click", async () => {
  $("options").open = false;
  deviceResult("");
  try { await refreshDevices(); $("devices-dlg").showModal(); } catch (e) { showError(e.message); }
});
on("devices-close", "click", () => $("devices-dlg").close());
on("device-name-form", "submit", (ev) => {
  ev.preventDefault();
  deviceAction("/api/devices/name", { name: $("device-name").value }, "Saved. The others see it with your next records.");
});
on("device-import", "click", () => $("device-file").click());
on("device-file", "change", async () => {
  const f = $("device-file").files[0];
  $("device-file").value = "";
  if (!f) return;
  try {
    const res = await fetch("/api/devices/import", { method: "POST", headers: { "Content-Type": "application/json", "X-Persona": "1" }, body: f });
    const r = await res.json();
    if (!res.ok) throw new Error(r.error);
    await refreshDevices();
    await refreshState();
    deviceResult("From " + r.device.name + ": " + r.signed + " new signed, " + r.proofs + " waiting timestamps.");
  } catch (e) { deviceResult(e.message, true); }
});

// ---- About: the version and its release notes ----

// renderNotes turns RELEASES.md into headings, lists and paragraphs,
// as text only: nothing in the notes runs as HTML. `code` spans keep
// their backquotes.
function renderNotes(md) {
  const out = [];
  let list = null, para = null;
  const flush = () => { list = null; para = null; };
  for (const raw of md.split("\n")) {
    const line = raw.trimEnd();
    if (line.startsWith("# ")) { flush(); continue; } // the file's title
    if (line.startsWith("## ")) { flush(); out.push(el("h3", line.slice(3))); continue; }
    if (line.trim() === "") { flush(); continue; }
    if (line.startsWith("- ")) {
      if (!list) { list = el("ul"); out.push(list); }
      para = el("li", line.slice(2));
      list.append(para);
      continue;
    }
    if (para) { para.textContent += " " + line.trim(); continue; }
    para = el("p", line.trim());
    out.push(para);
  }
  return out;
}

on("about-open", "click", async () => {
  $("options").open = false;
  try {
    const a = await api("/api/about");
    $("about-version").textContent = a.version;
    fill($("about-notes"), renderNotes(a.notes));
    $("about-dlg").showModal();
  } catch (e) { showError(e.message); }
});
