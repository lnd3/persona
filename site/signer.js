// The signer for solemn.network's pages: the persona app through NIP-46
// (remote signing through a relay, approved in the app), or a NIP-07
// browser extension if one is loaded. Each page calls mountSigner(el)
// for the "who signs" card and getSigner() when it needs a signature.
//
// The app connection is kept in localStorage so /attest, /recovery and
// /try-signer share it. What's kept is a transport key for this one
// channel, not your key: it can send requests to the app, and the app
// asks you before signing anything.
import { BunkerSigner, createNostrConnectURI, parseBunkerInput } from "https://esm.sh/nostr-tools@2.25.2/nip46";
import { generateSecretKey, getPublicKey } from "https://esm.sh/nostr-tools@2.25.2/pure";
import { nip19 } from "https://esm.sh/nostr-tools@2.25.2";

const STORE = "solemn.signer";
// The relays every page here uses, the same as the persona app's
// defaults: several, so one relay going away doesn't stop a page.
export const RELAYS = ["wss://nos.lol", "wss://relay.primal.net", "wss://nostr.data.haus", "wss://relay.nostr.wirednet.jp"];
// How long a shown nostrconnect code is waited on.
const CONNECT_WAIT = 10 * 60 * 1000;

let active = null;      // { kind: "app" | "nip07", pubkey, sign, close }
let pending = null;     // AbortController for the nostrconnect wait
let box = null;
const listeners = new Set();

function esc(s) {
  return String(s).replace(/[<>&"]/g, (c) => ({ "<": "&lt;", ">": "&gt;", "&": "&amp;", '"': "&quot;" }[c]));
}

const bytesToHex = (b) => Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
const hexToBytes = (h) => {
  if (!/^([0-9a-f]{2})+$/.test(h)) throw new Error("bad hex");
  return Uint8Array.from(h.match(/../g), (x) => parseInt(x, 16));
};

function short(pubkey) {
  const n = nip19.npubEncode(pubkey);
  return n.slice(0, 14) + "…" + n.slice(-6);
}

function load() {
  try { return JSON.parse(localStorage.getItem(STORE) || "null"); } catch { return null; }
}

function save(v) {
  if (v) localStorage.setItem(STORE, JSON.stringify(v)); else localStorage.removeItem(STORE);
}

function fromApp(signer, sk, pubkey) {
  save({ sk: bytesToHex(sk), bp: { pubkey: signer.bp.pubkey, relays: signer.bp.relays }, pubkey });
  return {
    kind: "app",
    pubkey,
    sign: (t) => signer.signEvent(t),
    getPublicKey: () => signer.getPublicKey(),
    close: () => signer.close(),
  };
}

function setActive(s) {
  if (active && active !== s) { try { active.close?.(); } catch {} }
  active = s;
  render();
  listeners.forEach((f) => f(active));
}

async function restore() {
  const st = load();
  if (!st) return;
  try {
    const sk = hexToBytes(st.sk);
    const signer = BunkerSigner.fromBunker(sk, { pubkey: st.bp.pubkey, relays: st.bp.relays, secret: null });
    setActive(fromApp(signer, sk, st.pubkey));
  } catch {
    save(null);
  }
}

function waitForApp() {
  cancelWait();
  const sk = generateSecretKey();
  const secret = bytesToHex(crypto.getRandomValues(new Uint8Array(12)));
  const uri = createNostrConnectURI({
    clientPubkey: getPublicKey(sk),
    relays: RELAYS,
    secret,
    name: location.host,
    url: location.origin,
  });
  const ctrl = new AbortController();
  pending = ctrl;
  const timer = setTimeout(() => ctrl.abort(), CONNECT_WAIT);
  render(uri);
  BunkerSigner.fromURI(sk, uri, {}, ctrl.signal)
    .finally(() => clearTimeout(timer))
    .then(async (signer) => {
      if (pending !== ctrl) { signer.close(); return; }
      pending = null;
      const pubkey = await signer.getPublicKey();
      setActive(fromApp(signer, sk, pubkey));
    })
    .catch((err) => {
      if (pending !== ctrl) return;
      pending = null;
      render(null, ctrl.signal.aborted ? "No connection from persona within 10 minutes. Try again." : "The app didn't connect: " + (err?.message ?? err));
    });
}

async function connectBunker(input) {
  cancelWait();
  const bp = await parseBunkerInput(input.trim());
  if (!bp) throw new Error("That isn't a bunker:// address.");
  const sk = generateSecretKey();
  const signer = BunkerSigner.fromBunker(sk, bp);
  render(null, null, "Waiting for persona to accept the connection…");
  await signer.connect();
  const pubkey = await signer.getPublicKey();
  setActive(fromApp(signer, sk, pubkey));
}

function cancelWait() {
  const p = pending;
  pending = null;
  p?.abort();
}

async function useExtension() {
  cancelWait();
  const pubkey = await window.nostr.getPublicKey();
  setActive({ kind: "nip07", pubkey, sign: (t) => window.nostr.signEvent(t), getPublicKey: () => window.nostr.getPublicKey() });
}

function disconnect() {
  cancelWait();
  if (active?.kind === "app") save(null);
  setActive(null);
}

function render(uri, error, note) {
  if (!box) return;
  if (active) {
    const how = active.kind === "app"
      ? "the persona app — each request waits for you to approve it there"
      : "your browser's signer extension (NIP-07)";
    box.innerHTML = `
      <p class="status ok">✓ Signing as <code>${esc(short(active.pubkey))}</code>, through ${how}.</p>
      <button class="btn secondary" data-act="disconnect">${active.kind === "app" ? "Disconnect" : "Use another signer"}</button>`;
    box.querySelector("[data-act=disconnect]").onclick = disconnect;
    return;
  }
  const ext = window.nostr && typeof window.nostr.getPublicKey === "function";
  box.innerHTML = `
    <p>Sign with the <a href="/#install">persona app</a>: it keeps your key and asks you before
      each signature. It has to be running and online; requests travel encrypted through a relay.</p>
    ${uri ? `
      <ol class="signer-steps">
        <li>In persona, open <strong>Websites</strong> and choose who to sign as.</li>
        <li>Paste this code into “Or paste the nostrconnect:// code the site shows”, then <strong>Connect</strong>.</li>
      </ol>
      <div class="signer-uri"><input type="text" readonly value="${esc(uri)}" aria-label="Connection code" />
        <button class="btn" data-act="copy">Copy</button></div>
      <p class="status warn">Waiting for persona to connect… <button class="linkish" data-act="cancel">Cancel</button></p>`
    : `<button class="btn" data-act="app">Connect the persona app</button>`}
    <details class="signer-more"${error || note ? " open" : ""}>
      <summary>Other ways to sign</summary>
      <label for="signer-bunker">Paste a <code>bunker://</code> address (persona: Websites → Make a bunker address)</label>
      <div class="signer-uri"><input type="text" id="signer-bunker" placeholder="bunker://…" spellcheck="false" autocomplete="off" />
        <button class="btn secondary" data-act="bunker">Connect</button></div>
      ${ext ? `<p><button class="btn secondary" data-act="ext">Use my browser's signer extension (NIP-07)</button></p>`
            : `<p class="hint">No browser signer extension (NIP-07) found on this page.</p>`}
    </details>
    ${note ? `<p class="status warn">${esc(note)}</p>` : ""}
    ${error ? `<p class="status err">${esc(error)}</p>` : ""}`;
  const on = (act, f) => { const b = box.querySelector(`[data-act=${act}]`); if (b) b.onclick = f; };
  on("app", waitForApp);
  on("cancel", () => { cancelWait(); render(); });
  on("copy", async () => {
    const inp = box.querySelector(".signer-uri input");
    try { await navigator.clipboard.writeText(inp.value); } catch { inp.select(); document.execCommand("copy"); }
    box.querySelector("[data-act=copy]").textContent = "Copied";
  });
  on("bunker", () => {
    connectBunker(box.querySelector("#signer-bunker").value).catch((err) => render(null, err?.message ?? String(err)));
  });
  on("ext", () => useExtension().catch((err) => render(null, "The extension refused: " + (err?.message ?? err))));
}

const STYLE = `
  .signer-uri { display: flex; gap: 8px; align-items: stretch; margin: 8px 0; }
  .signer-uri input { flex: 1; min-width: 0; margin: 0; padding: 8px 10px; font-family: ui-monospace, monospace; font-size: 0.8rem;
    border: 1px solid var(--border); border-radius: 8px; background: var(--card); color: var(--fg); box-sizing: border-box; }
  .signer-uri .btn { margin: 0; }
  .signer-steps { color: var(--muted); font-size: 0.93rem; padding-left: 20px; margin: 0 0 8px; }
  .signer-more { margin-top: 14px; font-size: 0.93rem; }
  .signer-more summary { cursor: pointer; color: var(--muted); }
  .btn.secondary { background: transparent; color: var(--accent); border: 1px solid var(--accent); }
  .linkish { background: none; border: none; color: var(--accent); cursor: pointer; padding: 0; font: inherit; text-decoration: underline; }
`;

// mountSigner fills el with the "who signs" controls and restores a kept
// app connection.
export async function mountSigner(el) {
  box = el;
  if (!document.getElementById("signer-style")) {
    const s = document.createElement("style");
    s.id = "signer-style";
    s.textContent = STYLE;
    document.head.appendChild(s);
  }
  render();
  await restore();
}

// getSigner returns the connected signer, or throws asking for one.
export function getSigner() {
  if (!active) {
    box?.scrollIntoView({ behavior: "smooth", block: "center" });
    throw new Error("Connect a signer first (above).");
  }
  return active;
}

// waitingText says where the approval happens, for status lines.
export function waitingText() {
  return active?.kind === "app" ? "Waiting for you to approve in persona…" : "Waiting for your signer's approval…";
}

export function onSignerChange(f) {
  listeners.add(f);
}
