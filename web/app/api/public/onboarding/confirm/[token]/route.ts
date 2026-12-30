import { clientIP } from "@/lib/client-ip";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

export async function POST(
  request: Request,
  context: { params: Promise<{ token: string }> }
) {
  const params = await context.params;
  const res = await fetch(
    `${API}/api/v1/public/onboarding/confirm/${params.token}`,
    {
      method: "POST",
      cache: "no-store",
      headers: { "X-Real-IP": clientIP(request), "Content-Type": "application/json" },
      // Optional: vom Mitglied korrigierte Daten (leerer Body = unverändert bestätigen)
      body: await request.text(),
    }
  );
  const data = await res.json().catch(() => ({}));
  return Response.json(data, { status: res.status });
}
