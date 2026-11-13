// /.well-known/apple-app-site-association (Rewrite in next.config.mjs). Inhalt aus der
// API (APP_IOS_APP_IDS); ohne Konfiguration 404.
const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

export const dynamic = "force-dynamic";

export async function GET() {
  const res = await fetch(`${API}/api/v1/public/app/apple-app-site-association`, { cache: "no-store" });
  if (!res.ok) return new Response("Not found", { status: 404 });
  return new Response(await res.text(), {
    status: 200,
    headers: { "Content-Type": "application/json", "Cache-Control": "public, max-age=3600" },
  });
}
