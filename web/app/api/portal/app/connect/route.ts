import { cookies } from "next/headers";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// „App verbinden“: neuer QR-Code und Kurzcode für die Mitglieder-App.
export async function POST() {
  const cookieStore = await cookies();
  const sessionToken = cookieStore.get("portal_session")?.value;
  if (!sessionToken) return Response.json({ error: "Unauthorized" }, { status: 401 });

  const res = await fetch(`${API}/api/v1/public/portal/app/connect`, {
    method: "POST",
    headers: { "X-Portal-Session": sessionToken },
    cache: "no-store",
  });
  const data = await res.json().catch(() => ({ error: "invalid response" }));
  return Response.json(data, { status: res.status, headers: { "Cache-Control": "no-store" } });
}
