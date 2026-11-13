import { auth } from "@/lib/auth";
import { NextResponse } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

type Ctx = { params: Promise<{ eegId: string; extensionId: string }> };

// Portal-Erweiterung ändern bzw. entfernen.
export async function PUT(request: Request, context: Ctx) {
  const { eegId, extensionId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/eegs/${eegId}/portal-extensions/${extensionId}`, {
    method: "PUT",
    headers: { Authorization: `Bearer ${session.accessToken}`, "Content-Type": "application/json" },
    body: await request.text(),
  });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), { status: res.status });
}

export async function DELETE(_request: Request, context: Ctx) {
  const { eegId, extensionId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/eegs/${eegId}/portal-extensions/${extensionId}`, {
    method: "DELETE",
    headers: { Authorization: `Bearer ${session.accessToken}` },
  });
  if (res.status === 204) return new Response(null, { status: 204 });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), { status: res.status });
}
