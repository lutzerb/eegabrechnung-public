"use server";

// Server Actions für die Now-Cast-Freigabe (Einstellungen › Now-Cast).

import { auth } from "@/lib/auth";
import { redirect } from "next/navigation";
import { revalidatePath } from "next/cache";
import { annehmenNowcastText, widerrufenNowcastFreigabe } from "@/lib/api";

function ziel(eegId: string, param: string): string {
  return `/eegs/${eegId}/settings?tab=nowcast&${param}`;
}

function fehlerText(err: unknown): string {
  return (err as { message?: string }).message || "Speichern fehlgeschlagen.";
}

export async function nowcastTextAnnehmen(formData: FormData) {
  const session = await auth();
  if (!session) redirect("/auth/signin");
  const eegId = String(formData.get("eeg_id") || "");
  let fehler: string | null = null;
  try {
    await annehmenNowcastText(session.accessToken!, eegId, {
      art: formData.get("art") === "avv" ? "avv" : "freigabe",
      fassung: String(formData.get("fassung") || ""),
      pruefsumme: String(formData.get("pruefsumme") || ""),
      name: String(formData.get("name") || "").trim(),
      funktion: String(formData.get("funktion") || "").trim(),
      vertretung_bestaetigt: formData.get("vertretung") === "on",
      verantwortung_bestaetigt: formData.get("verantwortung") === "on",
    });
    revalidatePath(`/eegs/${eegId}/settings`);
  } catch (err) {
    fehler = fehlerText(err);
  }
  if (fehler) redirect(ziel(eegId, `error=${encodeURIComponent(fehler)}`));
  redirect(ziel(eegId, "success=1"));
}

export async function nowcastFreigabeWiderrufen(formData: FormData) {
  const session = await auth();
  if (!session) redirect("/auth/signin");
  const eegId = String(formData.get("eeg_id") || "");
  if (formData.get("bestaetigt") !== "on") {
    redirect(ziel(eegId, `error=${encodeURIComponent("Bitte den Widerruf bestätigen.")}`));
  }
  let fehler: string | null = null;
  try {
    await widerrufenNowcastFreigabe(session.accessToken!, eegId);
    revalidatePath(`/eegs/${eegId}/settings`);
  } catch (err) {
    fehler = fehlerText(err);
  }
  if (fehler) redirect(ziel(eegId, `error=${encodeURIComponent(fehler)}`));
  redirect(ziel(eegId, "success=1"));
}
