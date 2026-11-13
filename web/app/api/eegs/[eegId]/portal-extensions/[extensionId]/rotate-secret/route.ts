import { auth } from "@/lib/auth";
import { NextResponse } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Neuer Signaturschlüssel für eine Portal-Erweiterung (Antwort einmalig mit Schlüssel).
export async function POST(_request: Request, context: { params: Promise<{ eegId: string; extensionId: string }> }) {
  const { eegId, extensionId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/eegs/${eegId}/portal-extensions/${extensionId}/rotate-secret`, {
    method: "POST",
    headers: { Authorization: `Bearer ${session.accessToken}` },
  });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), {
    status: res.status,
    headers: { "Cache-Control": "no-store" },
  });
}
