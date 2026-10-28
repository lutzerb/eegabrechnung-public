import { cookies } from "next/headers";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Bisher offener Betrag seit der letzten Rechnung (Mitgliederportal).
export async function GET() {
  const cookieStore = await cookies();
  const sessionToken = cookieStore.get("portal_session")?.value;
  if (!sessionToken) return Response.json({ error: "Unauthorized" }, { status: 401 });

  const res = await fetch(`${API}/api/v1/public/portal/open-balance`, {
    headers: { "X-Portal-Session": sessionToken },
    cache: "no-store",
  });
  const data = await res.json().catch(() => ({ error: "invalid response" }));
  return Response.json(data, { status: res.status, headers: { "Cache-Control": "no-store" } });
}
