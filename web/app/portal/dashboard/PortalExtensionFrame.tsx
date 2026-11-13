"use client";

// Portal-Erweiterung: bettet die Seite der Erweiterung ein und beantwortet ihre
// Token-Anfragen (postMessage) mit einem kurzlebigen Mitglieds-Token. Geantwortet wird
// nur dem eigenen iframe und nur an die Herkunft der Erweiterung; das Token steht nie
// in einer URL.

import { useEffect, useRef } from "react";
import {
  EXTENSION_SANDBOX,
  TOKEN_ERROR,
  TOKEN_RESPONSE,
  extensionOrigin,
  frameAllowed,
  isTokenRequest,
  type PortalExtensionTab,
} from "@/lib/portal-extensions";

export default function PortalExtensionFrame({ extension }: { extension: PortalExtensionTab }) {
  const frameRef = useRef<HTMLIFrameElement>(null);
  // Die Komponente läuft nur im Browser (dynamic, ssr: false).
  const origin = frameAllowed(extension.url, window.location.origin) ? extensionOrigin(extension.url) : "";

  useEffect(() => {
    if (!origin) return;
    async function onMessage(ev: MessageEvent) {
      const target = frameRef.current?.contentWindow;
      if (!target || ev.source !== target || ev.origin !== origin || !isTokenRequest(ev.data)) return;
      try {
        const res = await fetch(`/api/portal/extensions/${encodeURIComponent(extension.id)}/token`, {
          method: "POST",
          cache: "no-store",
        });
        const data = await res.json().catch(() => null);
        if (!res.ok || !data || typeof data.token !== "string") {
          target.postMessage({ type: TOKEN_ERROR, status: res.status }, origin);
          return;
        }
        target.postMessage({ type: TOKEN_RESPONSE, token: data.token, expires_in: data.expires_in }, origin);
      } catch {
        target.postMessage({ type: TOKEN_ERROR, status: 0 }, origin);
      }
    }
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [extension.id, origin]);

  if (!origin) {
    return (
      <div className="bg-white rounded-xl border border-slate-200 p-6 text-sm text-slate-500">
        Dieser Bereich ist derzeit nicht verfügbar.
      </div>
    );
  }

  return (
    <div className="bg-white rounded-xl border border-slate-200 overflow-hidden">
      <iframe
        ref={frameRef}
        src={extension.url}
        title={extension.title}
        sandbox={EXTENSION_SANDBOX}
        referrerPolicy="strict-origin"
        className="block w-full h-[75vh] min-h-[480px] border-0"
      />
    </div>
  );
}
