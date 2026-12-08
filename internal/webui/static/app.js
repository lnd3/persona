// persona's local page. Everything from relays is untrusted: it is only
// ever put into the page with textContent, never as HTML.
"use strict";

const $ = (id) => document.getElementById(id);

async function api(path, body) {
  const opts = body === undefined ? {} : {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Persona": "1" },
    body: JSON.stringify(body),
  };
  const res = await fetch(path, opts);
  if (res.status === 204) return null;
  let data = null;
  try { data = await res.json(); } catch (_) { /* not JSON */ }
  if (!res.ok) throw new Error((data && data.error) || ("request failed (" + res.status + ")"));
  return data;
}

function showError(msg) {
  const e = $("error");
  e.textContent = msg || "";
  e.hidden = !msg;
}

function li(text, cls) {
  const el = document.createElement("li");
  if (cls) el.className = cls;
  el.textContent = text;
  return el;
}

function fill(list, items) {
  list.replaceChildren(...items);
}

function ago(iso) {
  const s = Math.round((Date.now() - Date.parse(iso)) / 1000);
  if (s < 90) return "just now";
  if (s < 5400) return Math.round(s / 60) + " min ago";
  return Math.round(s / 3600) + " h ago";
}

function finding(f) {
  const el = document.createElement("li");
  const tag = document.createElement("span");
  tag.className = "tag " + (f.mine ? "ok" : "bad");
  tag.textContent = f.mine ? "YOURS" : "ALERT";
  const kind = f.claim_type.endsWith("key_successor") ? "accepts the identity of" : "revokes";
  el.append(tag, document.createTextNode(f.attester + " " + kind + " " + f.key + " — " + f.value));
  return el;
}

let state = null;

function render(st) {
  state = st;
  $("version").textContent = st.version;
  $("keystore").textContent = st.keystore;
  $("relays").textContent = st.relays.join(", ");
  $("create").hidden = st.exists;
  $("identity").hidden = !st.exists;
  $("keys").hidden = !st.exists;
  $("grants").hidden = !st.exists;
  $("sites").hidden = !st.exists;
  renderKeys(st);
  $("watch").hidden = !st.exists;
  $("publish").hidden = !st.exists;
  $("events").hidden = !st.exists;
  $("lock").hidden = !st.any_unlocked;
  const open = st.keys.filter((k) => k.unlocked).length;
  $("lockstate").textContent = !st.exists ? "no key yet" : !open ? "locked"
    : st.keys.length === 1 ? "unlocked" : open + " of " + st.keys.length + " unlocked";
  $("unlock-form").hidden = !st.exists || st.unlocked;
  $("unlock-note").hidden = $("unlock-form").hidden || st.keys.length < 2;
  $("npub").textContent = st.npub || "unlock once to show its npub";
  $("copy").hidden = !st.npub;
  $("generation").textContent = st.unlocked ? st.generation + " (since " + st.created.slice(0, 10) + ")" : "—";
  $("idle-note").hidden = !st.unlocked;
  $("idle-note").textContent = "Locks itself after " + st.idle_minutes + " minutes without use.";

  let status;
  if (st.checking) status = "Checking…";
  else if (st.watch_error) status = "Last check failed: " + st.watch_error;
  else if (!st.report) status = st.watched.length ? "Not checked yet." : "Unlock once so persona knows which keys to watch.";
  else status = "Checked " + ago(st.report.checked) + " for " + st.watched.length + " key(s); " +
    (st.report.alerts ? st.report.alerts + " alert(s)." : "nothing unexpected.") +
    " Checks every " + st.watch_every_minutes + " min while persona runs.";
  $("watch-status").textContent = status;
  const findings = st.report ? st.report.findings : [];
  fill($("finding-list"), findings.map(finding));
  const alerts = findings.filter((f) => !f.mine);
  $("alerts").hidden = alerts.length === 0;
  fill($("alert-list"), alerts.map(finding));
  fill($("advice"), (st.advice || []).map((a) => li(a)));
  $("foreign").hidden = st.foreign.length === 0;
  fill($("foreign-list"), st.foreign.map((f) =>
    li(f.label + " granted " + f.grantee + ": " + f.what + " (event " + f.event_id.slice(0, 16) + "…)")));
}

function button(text, fn, cls) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "small" + (cls ? " " + cls : "");
  b.textContent = text;
  b.addEventListener("click", fn);
  return b;
}

function span(text, cls) {
  const el = document.createElement("span");
  if (cls) el.className = cls;
  el.textContent = text;
  return el;
}

let lastActing = null;

function renderKeys(st) {
  const sel = $("acting");
  $("acting-wrap").hidden = st.keys.length < 2;
  fill(sel, st.keys.map((k) => {
    const o = document.createElement("option");
    o.value = k.label;
    o.textContent = k.label + (k.unlocked ? "" : " (locked)");
    o.selected = k.label === st.acting;
    return o;
  }));
  $("acting-label").textContent = st.acting;
  $("acting-role").textContent = st.role || "";
  fill($("key-list"), st.keys.map((k) => {
    const el = document.createElement("li");
    const row = document.createElement("div");
    row.className = "row";
    row.append(span(k.label), span(k.role, "pill"), span(k.unlocked ? "unlocked" : "locked", "muted"));
    if (k.label !== st.acting) row.append(button("Act as", () => actAs(k.label)));
    else row.append(span("acting", "tag ok"));
    const np = document.createElement("div");
    np.className = "muted";
    const code = document.createElement("code");
    code.className = "wrap";
    code.textContent = k.npub || "unlock once to show its npub";
    np.append(code);
    el.append(row, np);
    return el;
  }));
  fill($("grant-to-list"), st.keys.filter((k) => k.label !== st.acting).map((k) => {
    const o = document.createElement("option");
    o.value = k.label;
    return o;
  }));
  if (lastActing !== null && lastActing !== st.acting) { refreshEvents(); refreshGrants(); }
  lastActing = st.acting;
}

async function actAs(label) {
  try { render(await api("/api/act-as", { label })); showError(""); } catch (e) { showError(e.message); }
}

function keyName(label, npub) {
  return label || npub.slice(0, 16) + "…";
}

// grantItem renders g; blocked names the grantor whose grant (next to
// g in the tree) doesn't allow granting further, so g's branch doesn't
// reach it.
function grantItem(g, blocked, up) {
  const el = document.createElement("li");
  const from = keyName(g.from_label, g.from), to = keyName(g.to_label, g.to);
  const head = document.createElement("div");
  head.className = "row";
  const active = g.accepted && !g.withdrawn && !g.expired;
  head.append(span(from + " → " + to),
    span(g.state, "tag " + (active ? "ok" : g.withdrawn || g.expired ? "bad" : "")));
  const meta = document.createElement("div");
  meta.className = "muted";
  meta.textContent = (g.label ? "“" + g.label + "” · " : "") + "until " + g.not_after.slice(0, 10) + " · " + g.id.slice(0, 16) + "…";
  const caps = document.createElement("ul");
  caps.className = "caps";
  fill(caps, g.capabilities.map((c, i) => g.partly[i] ? li("withdrawn: " + c, "muted") : li("may: " + c)));
  const acts = document.createElement("div");
  acts.className = "row";
  if (g.can_accept) {
    acts.append(button("Accept", () => grantAction("/api/grant/accept", { id: g.id },
      "Accept this grant? This key then acts for " + from + " within it.")));
  }
  if (g.can_withdraw) {
    const mine = g.to === state.npub;
    acts.append(button(mine ? "Give up" : "Withdraw", () => grantAction("/api/grant/withdraw", { id: g.id },
      mine ? "Give up this grant? This key won't act for " + from + " under it any more."
        : "Withdraw " + from + "'s grant to " + to + "? Anything signed under it after the withdrawal stops counting" +
          (g.depth > 1 ? " on this branch." : "."))));
    const live = g.capabilities.filter((_, i) => !g.partly[i]);
    if (live.length > 1) {
      g.capabilities.forEach((c, i) => g.partly[i] || acts.append(button("Withdraw “" + c + "”", () =>
        grantAction("/api/grant/withdraw", { id: g.id, can: [capText(g.caps[i])] }, "Withdraw only “" + c + "”?"))));
    }
  }
  el.append(head, meta, caps);
  if (blocked) {
    el.append(span(up
      ? "This grant doesn't let " + to + " grant further, so the grant below doesn't count for " + from + "."
      : "Doesn't count for " + blocked + ": its grant above doesn't allow granting further.", "bad"));
  }
  el.append(acts);
  if (g.next && g.next.length) {
    const sub = document.createElement("ul");
    sub.className = "tree";
    // Below a grant (given): its sub-grants need it to allow granting on.
    // Above (held): each higher grant must allow granting on to reach.
    fill(sub, g.next.map((n) => up ? grantItem(n, !n.onward && keyName(n.from_label, n.from), true)
      : grantItem(n, !g.onward && keyName(g.from_label, g.from), false)));
    el.append(sub);
  }
  return el;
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

async function grantAction(path, body, question) {
  if (!window.confirm(question)) return;
  const list = $("grant-results");
  fill(list, [li("Signing and publishing…", "muted")]);
  try {
    const r = await api(path, body);
    showError("");
    fill(list, ["grant", "accept", "withdraw"].filter((k) => r[k]).map((k) => published(k, r[k])));
    setTimeout(refreshGrants, 1500);
  } catch (e) {
    fill(list, []);
    showError(e.message);
  }
}

async function refreshGrants() {
  if (!state || !state.exists) return;
  const btn = $("grants-refresh");
  btn.disabled = true;
  try {
    const data = await api("/api/grants");
    fill($("grant-up"), data.up.length ? data.up.map((g) => grantItem(g, false, true)) : [li("None.", "muted")]);
    fill($("grant-down"), data.down.length ? data.down.map((g) => grantItem(g, false, false)) : [li("None.", "muted")]);
  } catch (e) {
    fill($("grant-up"), [li("Couldn't fetch: " + e.message, "bad")]);
    fill($("grant-down"), []);
  } finally {
    btn.disabled = false;
  }
}

async function refreshState() {
  try { render(await api("/api/state")); } catch (e) { showError(e.message); }
}

async function refreshEvents() {
  if (!state || !state.exists) return;
  const btn = $("refresh");
  btn.disabled = true;
  try {
    const data = await api("/api/events");
    fill($("event-list"), data.events.map((e) => {
      const el = document.createElement("li");
      const head = document.createElement("div");
      head.className = "muted";
      head.textContent = "kind " + e.kind + " · " + new Date(e.created_at * 1000).toLocaleString() + " · " + e.id.slice(0, 16) + "…";
      const body = document.createElement("div");
      body.className = "content";
      body.textContent = e.content || JSON.stringify(e.tags);
      el.append(head, body);
      return el;
    }));
    if (!data.events.length) fill($("event-list"), [li("No events found yet.", "muted")]);
  } catch (e) {
    fill($("event-list"), [li("Couldn't fetch: " + e.message, "bad")]);
  } finally {
    btn.disabled = false;
  }
}

function on(id, ev, fn) { $(id).addEventListener(ev, fn); }

// movement collects the user's mouse or touch movement in the box (the
// seedmix collector) for the next new key; the backend decides when
// there's enough.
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
  } catch (e) { showError(e.message); }
});

on("unlock-form", "submit", async (ev) => {
  ev.preventDefault();
  try {
    render(await api("/api/unlock", { passphrase: $("unlock-pass").value }));
    showError("");
    refreshEvents();
    refreshGrants();
  } catch (e) { showError(e.message); }
  $("unlock-pass").value = "";
});

on("lock", "click", async () => {
  try { await api("/api/lock", {}); } catch (e) { showError(e.message); }
  refreshState();
});

on("copy", "click", () => { navigator.clipboard.writeText($("npub").textContent); });

on("check", "click", async () => {
  $("check").disabled = true;
  $("watch-status").textContent = "Checking…";
  try { render(await api("/api/check", {})); } catch (e) { showError(e.message); }
  $("check").disabled = false;
});

on("refresh", "click", refreshEvents);
on("grants-refresh", "click", refreshGrants);
on("acting", "change", () => actAs($("acting").value));

on("newkey-form", "submit", async (ev) => {
  ev.preventDefault();
  const a = $("newkey-pass").value, b = $("newkey-pass2").value;
  if (a !== b) { showError("The two passphrases differ."); return; }
  try {
    await movement("newkey-mix", "newkey-bar");
    render(await api("/api/keys/new", { label: $("newkey-label").value.trim(), role: $("newkey-role").value, passphrase: a }));
    showError("");
    $("newkey-pass").value = $("newkey-pass2").value = $("newkey-label").value = "";
  } catch (e) { showError(e.message); }
});

on("grant-form", "submit", async (ev) => {
  ev.preventDefault();
  const can = $("grant-can").value.split("\n").map((x) => x.trim()).filter(Boolean);
  const to = $("grant-to").value.trim();
  const days = parseInt($("grant-days").value, 10);
  if (!window.confirm("Let " + to + " act for " + state.acting + " for " + days + " days:\n\n" + can.join("\n"))) return;
  const list = $("grant-results");
  fill(list, [li("Signing and publishing…", "muted")]);
  try {
    const r = await api("/api/grant", { to, can, days, label: $("grant-label").value.trim() });
    showError("");
    fill(list, ["grant", "accept", "withdraw"].filter((k) => r[k]).map((k) => published(k, r[k])));
    setTimeout(refreshGrants, 1500);
  } catch (e) {
    fill(list, []);
    showError(e.message);
  }
});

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
    lines.push(li("Rebuilds: " + r.agreeing + " attester(s) got the same hashes. You decide whose word counts:"));
    r.rebuilds.forEach((b) => lines.push(li((b.agrees ? "same — " : "DIFFERS — ") + b.attester +
      (b.agrees ? "" : " (" + b.differs.join(", ") + ")"), b.agrees ? "ok" : "bad")));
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

// Websites (A022). Everything a site sends is shown with textContent.

function el(tag, text, cls) {
  const e = document.createElement(tag);
  if (text !== undefined) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}

function button(text, fn, cls) {
  const b = el("button", text, cls);
  b.type = "button";
  b.addEventListener("click", fn);
  return b;
}

function permText(p) {
  return p.startsWith("kind:") ? "always sign kind " + p.slice(5) : "always " + p + " encryption";
}

function siteItem(c) {
  const item = el("li");
  item.append(el("strong", c.name));
  if (c.site_named) item.append(el("span", " (the name the site gave itself" + (c.url ? ", " + c.url : "") + ")", "muted"));
  item.append(document.createTextNode(" signs as " + c.identity + " (" + c.npub.slice(0, 16) + "…)"));
  if (c.connected) {
    item.append(el("span", c.last_used ? " · last request " + ago(c.last_used) : " · connected", "muted"));
  } else {
    const p = el("p", "Waiting for the site. Give it this address (it works for one site, once):", "muted");
    const code = el("code", c.bunker, "wide");
    item.append(p, code, button("Copy", () => navigator.clipboard.writeText(c.bunker)));
  }
  if (c.always.length) {
    const ul = el("ul");
    c.always.forEach((perm) => {
      const row = el("li", permText(perm) + " ");
      row.append(button("Ask again", () => siteAction("/api/sites/remove", { id: c.id, perm })));
      ul.append(row);
    });
    item.append(ul);
  }
  item.append(button("Disconnect", () => {
    if (window.confirm("Disconnect " + c.name + "? Its requests won't be answered any more.")) {
      siteAction("/api/sites/remove", { id: c.id });
    }
  }));
  return item;
}

function requestItem(r) {
  const item = el("li");
  item.append(el("strong", r.site));
  if (r.site_named) item.append(el("span", " (the name the site gave itself)", "muted"));
  item.append(document.createTextNode(" " + r.what + " as " + r.identity + " (" + r.npub.slice(0, 16) + "…)"));
  if (r.warning) item.append(el("p", r.warning, "bad"));
  if (r.kind !== undefined) {
    if (r.content) item.append(el("pre", r.content));
    if (r.tags && r.tags.length) item.append(el("pre", r.tags.map((t) => JSON.stringify(t)).join("\n"), "muted"));
  }
  if (r.peer) item.append(el("p", "With: " + r.peer, "muted"));
  if (!r.unlocked) item.append(el("p", "Unlock " + r.identity + " to approve this.", "muted"));
  const answer = (decision) => siteAction("/api/sites/answer", { id: r.id, decision });
  const ok = button("Approve once", () => answer("once"));
  ok.disabled = !r.unlocked;
  item.append(ok);
  if (r.can_always) {
    const always = button(r.kind !== undefined ? "Always for kind " + r.kind : "Always for this site", () => answer("always"));
    always.disabled = !r.unlocked;
    item.append(always);
  }
  item.append(button("Reject", () => answer("reject")));
  return item;
}

function renderSites(d) {
  fill($("site-list"), d.sites.length ? d.sites.map(siteItem) : [li("No website connected.", "muted")]);
  fill($("request-list"), d.requests.map(requestItem));
  $("requests").hidden = !d.requests.length;
  document.title = d.requests.length ? "(" + d.requests.length + ") persona: a website is asking" : "persona";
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
      renderSites(d);
    }
  } catch (_) { /* shown on the next action */ }
}

async function siteAction(path, body) {
  try {
    const d = await api(path, body);
    showError("");
    sitesShown = JSON.stringify(d);
    renderSites(d);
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

refreshState().then(() => { refreshEvents(); refreshGrants(); refreshSites(); });
setInterval(refreshSites, 2000);
setInterval(refreshState, 30000);
