import { auth } from "@/lib/auth";
import { NextResponse } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Portal-Erweiterungen der EEG: Liste (ohne Schlüssel) und Anlegen (Antwort mit Schlüssel, einmalig).
export async function GET(_request: Request, context: { params: Promise<{ eegId: string }> }) {
  const { eegId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/eegs/${eegId}/portal-extensions`, {
    headers: { Authorization: `Bearer ${session.accessToken}` },
    cache: "no-store",
  });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), { status: res.status });
}

export async function POST(request: Request, context: { params: Promise<{ eegId: string }> }) {
  const { eegId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/eegs/${eegId}/portal-extensions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${session.accessToken}`, "Content-Type": "application/json" },
    body: await request.text(),
  });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), {
    status: res.status,
    headers: { "Cache-Control": "no-store" },
  });
}
