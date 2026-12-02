// The approval popup background.ts opens for every single
// getPublicKey/signEvent request. Reads the pending request straight
// out of chrome.storage.session (this page has full extension
// storage access, no message round-trip needed for that part) and
// sends the user's decision back to background.ts, which is the only
// place that actually touches key material (or asks the persona app
// to, A020).
//
// Everything a page supplied (origin, event content, tags) is escaped
// before it goes into the page: a page must not be able to change what
// this popup shows.

import { PENDING_KEY, type ApprovalDecision, type PendingApproval } from "../messages";
import { getActivePersonaForOrigin, getUnlocked, listPersonas } from "../storage";
import { encodeNpub } from "../nostr";
import { REFUSED_CLAIMS, WARN_CLAIMS, appState, claimType, esc, openApp, type AppState } from "../app";

const app = document.getElementById("app")!;

// The select's value for the app's key; extension keys use their hex.
const APP = "app";

function requestIdFromUrl(): string | null {
  return new URLSearchParams(window.location.search).get("requestId");
}

async function loadPending(requestId: string): Promise<PendingApproval | undefined> {
  const result = await chrome.storage.session.get(PENDING_KEY);
  const all = (result[PENDING_KEY] as Record<string, PendingApproval> | undefined) ?? {};
  return all[requestId];
}

function sendDecision(decision: ApprovalDecision): Promise<{ ok: boolean; error?: string }> {
  return chrome.runtime.sendMessage(decision);
}

function appLabel(st: AppState): string {
  const who = st.npub ? `${st.npub.slice(0, 16)}…` : "";
  if (!st.running) return "persona app (not running)";
  if (!st.exists) return "persona app (no key yet)";
  return `persona app ${who} (${st.unlocked ? "unlocked" : "locked"})`;
}

async function render(): Promise<void> {
  const requestId = requestIdFromUrl();
  if (!requestId) {
    app.innerHTML = `<p class="error">Malformed approval request.</p>`;
    return;
  }

  const pending = await loadPending(requestId);
  if (!pending) {
    app.innerHTML = `<p class="empty">This request is no longer waiting for a decision — it may have timed out or already been handled.</p>`;
    return;
  }

  const [personas, st] = await Promise.all([listPersonas(), appState()]);
  if (personas.length === 0 && !st) {
    app.innerHTML = `<p class="empty">No personas yet. Install the persona app, or open the persona signer's toolbar icon to create or import one.</p>
      <div class="buttons"><button class="deny" id="deny">Close</button></div>`;
    document.getElementById("deny")!.addEventListener("click", () => {
      void sendDecision({ type: "approval-decision", requestId, decision: "deny" });
      window.close();
    });
    return;
  }

  const active = await getActivePersonaForOrigin(pending.origin);
  let selected: string;
  if (active && st?.pubkey === active) selected = APP;
  else if (active && personas.some((p) => p.pubkeyHex === active)) selected = active;
  else if (st) selected = APP;
  else selected = personas[0]!.pubkeyHex;

  const ct = claimType(pending.event);
  let warning = "";
  if (ct && REFUSED_CLAIMS.includes(ct)) {
    warning = `<div class="warn"><b>Danger:</b> this would revoke your key or hand your identity to another key
      (<code>${esc(ct)}</code>). No website needs this. The persona app refuses it; deny it.</div>`;
  } else if (ct && WARN_CLAIMS[ct]) {
    warning = `<div class="warn">${esc(WARN_CLAIMS[ct])}</div>`;
  }
  const eventSummary = pending.event
    ? `<div class="event">kind ${pending.event.kind}${ct ? `\nclaim: ${esc(ct)}` : ""}\n${esc(JSON.stringify(pending.event.content))}</div>`
    : "";

  const options: string[] = [];
  if (st) {
    options.push(`<option value="${APP}" ${selected === APP ? "selected" : ""}>${esc(appLabel(st))}</option>`);
  }
  for (const p of personas) {
    options.push(
      `<option value="${p.pubkeyHex}" ${p.pubkeyHex === selected ? "selected" : ""}>${esc(p.label)} (${encodeNpub(p.pubkeyHex).slice(0, 16)}…, kept in the extension)</option>`,
    );
  }

  app.innerHTML = `
    <h1>${pending.method === "getPublicKey" ? "Share your public key?" : "Sign this event?"}</h1>
    <div class="origin">${esc(pending.origin)}</div>
    ${warning}
    ${eventSummary}
    <label for="persona">Act as</label>
    <select id="persona">${options.join("")}</select>
    <div id="detailRow"></div>
    <div class="error" id="error"></div>
    <div class="buttons">
      <button class="deny" id="deny">Deny</button>
      <button class="approve" id="approve">Approve</button>
    </div>
    <div class="build-info">${esc(__BUILD_INFO__)}</div>
  `;

  const select = document.getElementById("persona") as HTMLSelectElement;
  const detailRow = document.getElementById("detailRow")!;
  const errorBox = document.getElementById("error")!;
  const approveBtn = document.getElementById("approve")!;
  let current: AppState | undefined = st;

  async function refreshDetail(): Promise<void> {
    if (select.value === APP) {
      current = await appState();
      if (!current || !current.running) {
        detailRow.innerHTML = `<p class="note">Start the persona app (from your applications menu, or run <code>persona</code>), then approve.</p>`;
      } else if (!current.exists) {
        detailRow.innerHTML = `<p class="note">The persona app has no key yet. Create or import one there.</p>
          <button type="button" id="openApp">Open persona</button>`;
      } else if (!current.unlocked && pending!.method === "signEvent") {
        detailRow.innerHTML = `<p class="note">The persona app is locked. Unlock it in the app, then approve.</p>
          <button type="button" id="openApp">Open persona to unlock</button>`;
      } else {
        detailRow.innerHTML = `<p class="note">The persona app signs with its key; nothing leaves the app but the signature.</p>`;
      }
      document.getElementById("openApp")?.addEventListener("click", () => {
        openApp().catch((e) => (errorBox.textContent = e instanceof Error ? e.message : String(e)));
      });
      return;
    }
    const unlocked = await getUnlocked(select.value);
    detailRow.innerHTML = unlocked
      ? ""
      : `<label for="passphrase">Passphrase (unlocks this persona for the rest of the browser session)</label>
         <input type="password" id="passphrase" autofocus />`;
  }

  select.addEventListener("change", () => {
    errorBox.textContent = "";
    void refreshDetail();
  });
  await refreshDetail();

  document.getElementById("deny")!.addEventListener("click", () => {
    void sendDecision({ type: "approval-decision", requestId, decision: "deny" });
    window.close();
  });

  approveBtn.addEventListener("click", () => {
    void (async () => {
      errorBox.textContent = "";
      let decision: ApprovalDecision;
      if (select.value === APP) {
        current = await appState(); // the user may have unlocked or started it meanwhile
        if (!current?.running || !current.pubkey) {
          errorBox.textContent = "The persona app isn't running, or has no key.";
          return;
        }
        decision = { type: "approval-decision", requestId, decision: "approve", pubkeyHex: current.pubkey, via: "app" };
      } else {
        const passphraseInput = document.getElementById("passphrase") as HTMLInputElement | null;
        const passphrase = passphraseInput?.value;
        if (passphraseInput && !passphrase) {
          errorBox.textContent = "Enter the passphrase to unlock this persona.";
          return;
        }
        decision = { type: "approval-decision", requestId, decision: "approve", pubkeyHex: select.value, passphrase };
      }
      const outcome = await sendDecision(decision);
      if (outcome.ok) {
        window.close();
        return;
      }
      // Deliberately not closing: the request is still pending (see
      // background.ts's own handleApprovalDecision), so a wrong
      // passphrase or a locked app lets the user just retry rather
      // than having to re-trigger the whole request from the page.
      errorBox.textContent = outcome.error ?? "approval failed";
      await refreshDetail();
    })();
  });
}

void render();
