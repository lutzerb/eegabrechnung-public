import { auth } from "@/lib/auth";
import { NextResponse } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// App-Backend widerrufen; der API-Schlüssel gilt sofort nicht mehr.
export async function POST(_request: Request, context: { params: Promise<{ backendId: string }> }) {
  const { backendId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/app-backends/${backendId}/revoke`, {
    method: "POST",
    headers: { Authorization: `Bearer ${session.accessToken}` },
  });
  if (res.status === 204) return new Response(null, { status: 204 });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), { status: res.status });
}
