import { NextRequest } from "next/server";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

// Signierter, kurzlebiger PDF-Link für Apps (ohne Login). Die API prüft Signatur und
// Ablauf; ungültige Links ergeben 404, ein erreichtes Limit 429 (mit Retry-After).
export async function GET(request: NextRequest, context: { params: Promise<{ id: string }> }) {
  const { id } = await context.params;
  const exp = request.nextUrl.searchParams.get("exp") ?? "";
  const sig = request.nextUrl.searchParams.get("sig") ?? "";
  const res = await fetch(
    `${API}/api/v1/public/app/invoices/${encodeURIComponent(id)}/pdf?exp=${encodeURIComponent(exp)}&sig=${encodeURIComponent(sig)}`,
    { cache: "no-store" },
  );
  if (res.status === 429) {
    return new Response("Too many requests", {
      status: 429,
      headers: { "Retry-After": res.headers.get("Retry-After") ?? "60" },
    });
  }
  if (!res.ok || !res.body) return new Response("Not found", { status: 404 });
  return new Response(res.body, {
    status: 200,
    headers: {
      "Content-Type": "application/pdf",
      "Content-Disposition": res.headers.get("Content-Disposition") ?? "inline",
      "Cache-Control": "no-store",
      "X-Robots-Tag": "noindex, nofollow",
    },
  });
}
