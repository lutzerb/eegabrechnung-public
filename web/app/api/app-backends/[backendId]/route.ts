import { auth } from "@/lib/auth";
import { NextResponse } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// App-Backend ändern (Name, Rückruf-Adresse, Rückruf-Schlüssel).
export async function PUT(request: Request, context: { params: Promise<{ backendId: string }> }) {
  const { backendId } = await context.params;
  const session = await auth();
  if (!session?.accessToken) return NextResponse.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/app-backends/${backendId}`, {
    method: "PUT",
    headers: { Authorization: `Bearer ${session.accessToken}`, "Content-Type": "application/json" },
    body: await request.text(),
  });
  return NextResponse.json(await res.json().catch(() => ({ error: "invalid response" })), { status: res.status });
}
