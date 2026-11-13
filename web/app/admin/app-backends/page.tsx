import { auth } from "@/lib/auth";
import { redirect } from "next/navigation";
import Link from "next/link";
import { listAppBackends, type AppBackend } from "@/lib/api";
import AppBackendsAdmin from "./AppBackendsAdmin";

// App-Schnittstelle Stufe 1: App-Backends der Organisation (nur Admins).
export default async function AppBackendsPage() {
  const session = await auth();
  if (!session) redirect("/auth/signin");
  if (session.role !== "admin") redirect("/eegs");

  let backends: AppBackend[] | null = null;
  try {
    backends = await listAppBackends(session.accessToken!);
  } catch {
    backends = null;
  }

  return (
    <div className="p-8 max-w-3xl">
      <div className="mb-6">
        <Link href="/admin/users" className="text-sm text-slate-500 hover:text-slate-700">
          ← Benutzerverwaltung
        </Link>
        <h1 className="text-2xl font-bold text-slate-900 mt-2">App-Backends</h1>
        <p className="text-slate-500 mt-1 text-sm">
          Dienste, über die sich Mitglieder-Apps anmelden. Ein App-Backend erreicht mit seinem API-Schlüssel nur
          Mitglieder dieser Organisation. Der Tab „App verbinden“ im Mitgliederportal erscheint, sobald ein aktives
          App-Backend angelegt ist.
        </p>
      </div>
      {backends === null ? (
        <div className="p-4 bg-slate-50 border border-slate-200 rounded-lg text-sm text-slate-600">
          Die App-Schnittstelle ist an diesem Server ausgeschaltet (APP_INTERFACE_ENABLED).
        </div>
      ) : (
        <AppBackendsAdmin backends={backends} />
      )}
    </div>
  );
}
