const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

export async function GET(req: Request) {
  const token = new URL(req.url).searchParams.get("token");
  if (!token) return Response.json({ error: "invalid request" }, { status: 400 });
  const res = await fetch(`${API}/api/v1/public/portal/reregistration/${encodeURIComponent(token)}`);
  return Response.json(await res.json().catch(() => ({})), { status: res.status });
}

export async function POST(req: Request) {
  const { token, participation_factor } = await req.json().catch(() => ({}));
  if (!token || typeof token !== "string") return Response.json({ error: "invalid request" }, { status: 400 });
  const res = await fetch(`${API}/api/v1/public/portal/reregistration/${encodeURIComponent(token)}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(typeof participation_factor === "number" ? { participation_factor } : {}),
  });
  return Response.json(await res.json().catch(() => ({})), { status: res.status });
}
