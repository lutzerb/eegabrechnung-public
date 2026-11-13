import { cookies } from "next/headers";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Kurzlebiges Mitglieds-Token für eine eingebettete Portal-Erweiterung.
export async function POST(_request: Request, context: { params: Promise<{ extensionId: string }> }) {
  const { extensionId } = await context.params;
  const cookieStore = await cookies();
  const sessionToken = cookieStore.get("portal_session")?.value;
  if (!sessionToken) return Response.json({ error: "Unauthorized" }, { status: 401 });

  const res = await fetch(`${API}/api/v1/public/portal/extensions/${encodeURIComponent(extensionId)}/token`, {
    method: "POST",
    headers: { "X-Portal-Session": sessionToken },
    cache: "no-store",
  });
  const data = await res.json().catch(() => ({ error: "invalid response" }));
  return Response.json(data, { status: res.status, headers: { "Cache-Control": "no-store" } });
}
