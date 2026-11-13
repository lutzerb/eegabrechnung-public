import { cookies } from "next/headers";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Verbindungswunsch bestätigen oder ablehnen.
export async function POST(_request: Request, context: { params: Promise<{ pairingId: string; action: string }> }) {
  const { pairingId, action } = await context.params;
  if (action !== "confirm" && action !== "reject") return Response.json({ error: "not found" }, { status: 404 });
  const sessionToken = (await cookies()).get("portal_session")?.value;
  if (!sessionToken) return Response.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(
    `${API}/api/v1/public/portal/app/pairings/${encodeURIComponent(pairingId)}/${action}`,
    { method: "POST", headers: { "X-Portal-Session": sessionToken }, cache: "no-store" },
  );
  if (res.status === 204) return new Response(null, { status: 204 });
  const data = await res.json().catch(() => ({ error: "invalid response" }));
  return Response.json(data, { status: res.status });
}
