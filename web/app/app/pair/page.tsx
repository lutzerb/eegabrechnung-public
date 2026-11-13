import type { Metadata } from "next";
import { headers } from "next/headers";
import { androidIntentUrl, validPairToken } from "@/lib/app-pair";

// Ausweichseite, wenn ein App-Link /app/pair?t=… im Browser landet statt in der App:
// App nicht installiert, Desktop, In-App-Browser der Mail-App oder nicht verifizierter
// App-Link. Der Token ist ein Geheimnis: Die Seite verbraucht ihn nicht, ruft damit keine
// API auf und übernimmt ihn nur unter Android und nach Formatprüfung in den
// intent://-Link des Buttons. Keine automatische Weiterleitung.

export const dynamic = "force-dynamic";

export const metadata: Metadata = {
  robots: { index: false, follow: false },
  referrer: "no-referrer",
};

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

type AppInfo = { display_name: string; ios_url: string; android_url: string; android_package: string; link_host?: string };

// host: der Host, unter dem die Seite aufgerufen wurde. Die API gibt ihn als link_host
// nur zurück, wenn er eine eingetragene Domain einer Organisation ist; nur dann entsteht
// der intent://-Link (ein gefälschter Host-Header lenkt den Token so nirgendwohin um).
async function loadAppInfo(host: string): Promise<AppInfo | null> {
  try {
    const res = await fetch(`${API}/api/v1/public/app/info?host=${encodeURIComponent(host)}`, { cache: "no-store" });
    return res.ok ? ((await res.json()) as AppInfo) : null;
  } catch {
    return null;
  }
}

type Props = { searchParams: Promise<{ [key: string]: string | string[] | undefined }> };

export default async function AppPairFallbackPage({ searchParams }: Props) {
  const h = await headers();
  const ua = h.get("user-agent") ?? "";
  const host = (h.get("x-forwarded-host") ?? h.get("host") ?? "").split(",")[0].trim();
  const isAndroid = /android/i.test(ua);
  const isIOS = /iphone|ipad|ipod/i.test(ua);
  const info = await loadAppInfo(host);
  const appName = info?.display_name || "App";
  const token = validPairToken((await searchParams).t);
  const intentUrl =
    info && isAndroid && token && info.link_host
      ? androidIntentUrl(info.link_host, token, info.android_package, info.android_url)
      : null;

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-4">
      <div className="bg-white rounded-2xl shadow-md p-8 max-w-md w-full text-center space-y-5">
        <h1 className="text-xl font-semibold text-slate-900">{appName} verbinden</h1>
        {!info ? (
          <p className="text-sm text-slate-600">Die App-Anmeldung ist auf diesem Server nicht eingerichtet.</p>
        ) : (
          <>
            <p className="text-sm text-slate-600">
              Dieser Link meldet Sie in der {appName === "App" ? "App" : `App „${appName}“`} an. Er hat sich im Browser
              geöffnet statt direkt in der App.
            </p>
            {intentUrl && (
              <a
                href={intentUrl}
                className="block w-full text-center px-4 py-3 text-base font-semibold rounded-lg bg-slate-900 text-white hover:bg-slate-800 transition-colors"
              >
                In der App öffnen
              </a>
            )}
            {isIOS && (
              <p className="text-sm text-slate-600">
                Am iPhone: Öffnen Sie die App und fordern Sie dort einen neuen Anmeldelink an oder geben Sie den Kurzcode
                aus dem Mitgliederportal ein.
              </p>
            )}
            <p className="text-sm text-slate-600">
              Ist die App nicht installiert, laden Sie sie aus dem Store. Der Link gilt nur kurz; ist er abgelaufen,
              fordern Sie in der App einen neuen an.
            </p>
            <div className="flex flex-wrap justify-center gap-3">
              {info.ios_url && !isAndroid && (
                <a
                  href={info.ios_url}
                  rel="noopener noreferrer"
                  className="px-4 py-2 text-sm font-medium rounded-lg border border-slate-300 text-slate-700 hover:bg-slate-50"
                >
                  App für iPhone laden
                </a>
              )}
              {info.android_url && !isIOS && (
                <a
                  href={info.android_url}
                  rel="noopener noreferrer"
                  className="px-4 py-2 text-sm font-medium rounded-lg border border-slate-300 text-slate-700 hover:bg-slate-50"
                >
                  App für Android laden
                </a>
              )}
            </div>
          </>
        )}
      </div>
    </div>
  );
}
