import { cookies } from "next/headers";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Lastspitze — jede Viertelstunde eines Monats.
export async function GET(request: Request) {
  const cookieStore = await cookies();
  const sessionToken = cookieStore.get("portal_session")?.value;
  if (!sessionToken) return Response.json({ error: "Unauthorized" }, { status: 401 });

  const url = new URL(request.url);
  const qs = new URLSearchParams({
    meter_point_id: url.searchParams.get("meter_point_id") ?? "",
    month: url.searchParams.get("month") ?? "",
  });
  const res = await fetch(`${API}/api/v1/public/portal/load-peaks/detail?${qs}`, {
    headers: { "X-Portal-Session": sessionToken },
    cache: "no-store",
  });
  const data = await res.json().catch(() => ({ error: "invalid response" }));
  return Response.json(data, { status: res.status, headers: { "Cache-Control": "no-store" } });
}
