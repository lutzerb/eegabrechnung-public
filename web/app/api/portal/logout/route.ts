import { cookies } from "next/headers";

const API = process.env.API_INTERNAL_URL || "http://localhost:8080";

export async function POST() {
  const cookieStore = await cookies();
  const sessionToken = cookieStore.get("portal_session")?.value;
  if (sessionToken) {
    // Beende die Sitzung auch serverseitig; das Cookie wird in jedem Fall gelöscht.
    try {
      await fetch(`${API}/api/v1/public/portal/logout`, {
        method: "POST",
        headers: { "X-Portal-Session": sessionToken },
        cache: "no-store",
      });
    } catch {
      // API nicht erreichbar: Cookie trotzdem entfernen.
    }
  }
  cookieStore.delete("portal_session");
  return Response.json({ ok: true });
}
