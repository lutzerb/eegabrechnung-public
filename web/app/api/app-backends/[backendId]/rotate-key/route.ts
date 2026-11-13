import { auth } from "@/lib/auth";
import { NextResponse } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Neuer API-Schlüssel für ein App-Backend (Antwort einmalig mit Schlüssel).
export async function POST(_request: Request, context: { params: Promise<{ backendId: string }> }) {
  const { backendId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/app-backends/${backendId}/rotate-key`, {
    method: "POST",
    headers: { Authorization: `Bearer ${session.accessToken}` },
  });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), {
    status: res.status,
    headers: { "Cache-Control": "no-store" },
  });
}
