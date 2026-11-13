import { cookies } from "next/headers";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Gerät trennen; wirkt sofort.
export async function DELETE(_request: Request, context: { params: Promise<{ deviceId: string }> }) {
  const { deviceId } = await context.params;
  const sessionToken = (await cookies()).get("portal_session")?.value;
  if (!sessionToken) return Response.json({ error: "Unauthorized" }, { status: 401 });
  const res = await fetch(`${API}/api/v1/public/portal/app/devices/${encodeURIComponent(deviceId)}`, {
    method: "DELETE",
    headers: { "X-Portal-Session": sessionToken },
    cache: "no-store",
  });
  if (res.status === 204) return new Response(null, { status: 204 });
  const data = await res.json().catch(() => ({ error: "invalid response" }));
  return Response.json(data, { status: res.status });
}
