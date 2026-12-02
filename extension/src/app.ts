// The link to the installed persona app (A020): one key, held by the
// app, instead of a second key in the extension. The browser starts the
// app's native messaging host (`persona`, registered by the app itself)
// and only lets this extension's ID reach it. The extension still asks
// for approval of every request in its own popup (A012); the app has to
// be unlocked, and it refuses key revocation and successor claims for
// web pages whatever is approved here.

import type { SignedEvent, UnsignedEventTemplate } from "./nostr";

export const HOST = "network.solemn.persona";

export interface AppState {
  running: boolean;
  exists: boolean;
  unlocked: boolean;
  pubkey?: string;
  npub?: string;
  version?: string;
}

export interface AppReply {
  ok: boolean;
  result?: unknown;
  error?: string;
  // not_running, locked, no_key, refused, error, or no_host (the app
  // isn't installed or registered)
  code?: string;
}

interface AppRequest {
  type: "state" | "getPublicKey" | "signEvent" | "open";
  origin?: string;
  event?: UnsignedEventTemplate;
}

/** One request to the app. Never throws. */
export function askApp(req: AppRequest): Promise<AppReply> {
  return new Promise((resolve) => {
    try {
      chrome.runtime.sendNativeMessage(HOST, { id: crypto.randomUUID(), ...req }, (reply: AppReply | undefined) => {
        const err = chrome.runtime.lastError;
        if (err || !reply) {
          resolve({ ok: false, code: "no_host", error: "The persona app isn't installed (or hasn't started once yet)." });
          return;
        }
        resolve(reply);
      });
    } catch (e) {
      resolve({ ok: false, code: "no_host", error: e instanceof Error ? e.message : String(e) });
    }
  });
}

/** The app's state, or undefined when the app isn't installed. */
export async function appState(): Promise<AppState | undefined> {
  const r = await askApp({ type: "state" });
  if (!r.ok) return undefined;
  return r.result as AppState;
}

export async function appSign(event: UnsignedEventTemplate, origin: string): Promise<SignedEvent> {
  const r = await askApp({ type: "signEvent", event, origin });
  if (!r.ok) throw new Error(r.error ?? "the persona app didn't sign");
  return r.result as SignedEvent;
}

export async function appPublicKey(): Promise<string> {
  const r = await askApp({ type: "getPublicKey" });
  if (!r.ok) throw new Error(r.error ?? "the persona app didn't answer");
  return r.result as string;
}

/** Opens the app in a new tab, so the user can unlock it. */
export async function openApp(): Promise<void> {
  const r = await askApp({ type: "open" });
  if (!r.ok) throw new Error(r.error ?? "couldn't open the persona app");
  const url = (r.result as { url: string }).url;
  if (!/^http:\/\/127\.0\.0\.1:\d+\/launch\?t=/.test(url)) throw new Error("unexpected link from the app");
  await chrome.tabs.create({ url });
}

/** Escapes text for HTML, for anything a page or the app supplied. */
export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]!);
}

// Claim types the popup warns about. The app refuses the first two for
// web pages; a guardian claim is allowed (solemn.network/recovery uses
// it) but gives someone a part in recovering your identity.
export const REFUSED_CLAIMS = ["network.solemn.core.key_revoke", "network.solemn.core.key_successor"];
export const WARN_CLAIMS: Record<string, string> = {
  "network.solemn.core.recovery_guardian":
    "This makes someone one of your recovery guardians. Enough guardians together can move your identity to a new key. Approve only if you chose this person yourself.",
  "network.solemn.core.recovery_confirm":
    "This confirms a key recovery. Approve only if you're part of a recovery you know about.",
};

export function claimType(event: UnsignedEventTemplate | undefined): string | undefined {
  return event?.tags.find((t) => t[0] === "claim_type")?.[1];
}
