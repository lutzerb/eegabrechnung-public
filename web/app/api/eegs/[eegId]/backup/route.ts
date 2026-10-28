import { auth } from "@/lib/auth";
import { NextRequest } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

export const dynamic = "force-dynamic";

export async function GET(
  request: NextRequest,
  context: { params: Promise<{ eegId: string }> }
) {
  const params = await context.params;
  const session = await auth();
  if (!session?.accessToken) {
    return Response.json({ error: "Nicht angemeldet." }, { status: 401 });
  }

  let res: Response;
  try {
    res = await fetch(`${API}/api/v1/eegs/${params.eegId}/backup${request.nextUrl.search}`, {
      headers: { Authorization: `Bearer ${session.accessToken}` },
    });
  } catch {
    return Response.json(
      { error: "Backup-Dienst nicht erreichbar. Der Export wurde abgebrochen." },
      { status: 502 }
    );
  }

  // Fehler immer als JSON zurückgeben, nie als Download: eine Fehlerantwort ohne
  // Content-Type landete im Browser sonst als "backup.txt" im Download-Ordner.
  if (!res.ok || !res.body) {
    const raw = await res.text().catch(() => "");
    let message = raw.trim();
    try {
      const parsed = JSON.parse(raw);
      if (parsed?.error) message = String(parsed.error);
    } catch {
      // kein JSON — Rohtext behalten
    }
    return Response.json(
      { error: message || `Backup fehlgeschlagen (HTTP ${res.status}).` },
      { status: res.ok ? 502 : res.status }
    );
  }

  // Body durchreichen statt puffern: der Export kann mehrere hundert MB groß sein,
  // res.arrayBuffer() hätte ihn komplett in den Speicher des web-Containers geladen.
  return new Response(res.body, {
    status: 200,
    headers: {
      "Content-Type": "application/json",
      "Content-Disposition":
        res.headers.get("Content-Disposition") || `attachment; filename="backup.json"`,
      "Cache-Control": "no-store",
    },
  });
}
