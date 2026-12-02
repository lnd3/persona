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
  $("watch").hidden = !st.exists;
  $("publish").hidden = !st.exists;
  $("events").hidden = !st.exists;
  $("lock").hidden = !st.unlocked;
  $("lockstate").textContent = !st.exists ? "no key yet" : st.unlocked ? "unlocked" : "locked";
  $("unlock-form").hidden = !st.exists || st.unlocked;
  $("npub").textContent = st.npub || "unlock once to show your npub";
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

  const bridged = st.bridged || [];
  $("bridge").hidden = bridged.length === 0;
  fill($("bridge-list"), bridged.map((b) =>
    li(new Date(b.at).toLocaleString() + " · " + b.origin + " · kind " + b.kind + " · " + b.id.slice(0, 16) + "…")));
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

on("create-form", "submit", async (ev) => {
  ev.preventDefault();
  const a = $("create-pass").value, b = $("create-pass2").value;
  if (a !== b) { showError("The two passphrases differ."); return; }
  try {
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

function renderVerify(r) {
  const verdict = $("verify-verdict");
  verdict.className = "verdict " + (r.ok ? "ok" : "bad");
  verdict.textContent = r.ok
    ? "OK: the creator signed exactly these files with a good key."
    : "NOT OK: don't trust these files on the creator's word.";
  const lines = [li(r.app + " " + r.tag + " by " + r.creator)];
  let key = "Creator's key: " + r.key_state;
  if (r.moved_to) key += " (moved to " + r.moved_to + ")";
  lines.push(li(key));
  lines.push(li("Files checked: " + r.file_count));
  r.signed.forEach((s) => {
    const label = !s.valid ? "Signed release (doesn't count): " : s.match ? "Signed release (matches): " : "Signed release (your files differ): ";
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
  fill($("verify-lines"), lines);
  fill($("verify-limits"), r.limits.map((l) => li(l)));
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

refreshState().then(refreshEvents);
setInterval(refreshState, 30000);
