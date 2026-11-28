import { auth } from "@/lib/auth";
import { redirect } from "next/navigation";
import { getEEG, getMember, getTariff, listInvoices, listMemberTariffs, getMemberSepaMandateHistory, listExtraMeters } from "@/lib/api";
import { formatIBAN } from "@/lib/validation";
import { formatAddress } from "@/lib/address";
import Link from "next/link";
import { MeterPointStatusBadge } from "@/components/meter-point-status-badge";
import AustrittDialog from "./AustrittDialog";
import DeleteMeterPointButton from "./DeleteMeterPointButton";

interface Props {
  params: Promise<{ eegId: string; memberId: string }>;
}

const BUSINESS_ROLE_LABELS: Record<string, string> = {
  privat:               "Privatperson",
  kleinunternehmer:     "Kleinunternehmer",
  verein:               "Verein",
  landwirt_pauschaliert:"Landwirt (pauschaliert, § 22 UStG)",
  landwirt:             "Landwirt (buchführungspflichtig)",
  unternehmen:          "Unternehmen",
  gemeinde_bga:         "Gemeinde (BgA)",
  gemeinde_hoheitlich:  "Gemeinde (hoheitlich)",
};

const STATUS_LABELS: Record<string, { label: string; color: string }> = {
  ACTIVE:     { label: "Aktiv",        color: "bg-green-100 text-green-700" },
  REGISTERED: { label: "Angemeldet",   color: "bg-blue-100 text-blue-700" },
  NEW:        { label: "Neu",          color: "bg-yellow-100 text-yellow-700" },
  INACTIVE:   { label: "Inaktiv",      color: "bg-slate-100 text-slate-500" },
};

const INVOICE_STATUS: Record<string, { label: string; cls: string }> = {
  draft:     { label: "Entwurf",    cls: "bg-slate-100 text-slate-600" },
  finalized: { label: "Finalisiert", cls: "bg-green-50 text-green-700" },
  pending:   { label: "Ausstehend", cls: "bg-yellow-50 text-yellow-700" },
  sent:      { label: "Versendet",  cls: "bg-blue-50 text-blue-700" },
  paid:      { label: "Bezahlt",    cls: "bg-green-50 text-green-700" },
  cancelled: { label: "Storniert",  cls: "bg-red-50 text-red-700" },
};

function formatDate(dateStr: string | undefined | null): string {
  if (!dateStr) return "—";
  try {
    return new Date(dateStr).toLocaleDateString("de-AT", {
      day: "2-digit",
      month: "2-digit",
      year: "numeric",
    });
  } catch {
    return dateStr;
  }
}

function formatCurrency(amount: number): string {
  return new Intl.NumberFormat("de-AT", { style: "currency", currency: "EUR" }).format(amount);
}

export default async function MemberDetailPage({ params }: Props) {
  const session = await auth();
  if (!session) redirect("/auth/signin");

  const { eegId, memberId } = await params;

  let eeg = null;
  let member = null;
  let loadError: string | null = null;

  try {
    [eeg, member] = await Promise.all([
      getEEG(session.accessToken!, eegId),
      getMember(session.accessToken!, eegId, memberId),
    ]);
  } catch (err: unknown) {
    const apiError = err as { message?: string };
    loadError = apiError.message || "Fehler beim Laden des Mitglieds.";
  }

  // Fetch invoices filtered by member
  let invoices: Awaited<ReturnType<typeof listInvoices>> = [];
  try {
    const allInvoices = await listInvoices(session.accessToken!, eegId);
    invoices = allInvoices.filter((inv) => inv.member_id === memberId);
  } catch {
    // non-fatal
  }

  // Active Individualtarif for this member, if any
  let activeIndividualtarif: Awaited<ReturnType<typeof listMemberTariffs>>[number] | null = null;
  try {
    const memberTariffs = await listMemberTariffs(session.accessToken!, eegId, memberId);
    activeIndividualtarif = memberTariffs.find((t) => t.is_active) || null;
  } catch {
    // non-fatal
  }

  // Assigned EEG-wide plan (for the fee-override overview), when it is the one in effect
  let assignedPlan: Awaited<ReturnType<typeof getTariff>> | null = null;
  const effectiveTariff = member?.effective_tariff ?? null;
  if (effectiveTariff?.source === "assigned" && effectiveTariff.schedule_id) {
    try {
      assignedPlan = await getTariff(session.accessToken!, eegId, effectiveTariff.schedule_id);
    } catch {
      // non-fatal
    }
  }
  const overridePlan = activeIndividualtarif ?? assignedPlan;

  // Archived SEPA mandate history (past IBANs), for audit purposes
  let mandateHistory: Awaited<ReturnType<typeof getMemberSepaMandateHistory>> = [];
  try {
    mandateHistory = await getMemberSepaMandateHistory(session.accessToken!, eegId, memberId);
  } catch {
    // non-fatal
  }

  // Zusatzzähler (manually-read submeters) for this member — feature is off by default
  let extraMeters: Awaited<ReturnType<typeof listExtraMeters>> = [];
  if (eeg?.extra_meters_enabled) {
    try {
      extraMeters = await listExtraMeters(session.accessToken!, eegId, memberId);
    } catch {
      // non-fatal
    }
  }

  if (loadError || !member) {
    return (
      <div className="p-8">
        <div className="p-4 bg-red-50 border border-red-200 rounded-lg text-red-700">
          <p className="font-medium">Fehler</p>
          <p className="text-sm mt-1">{loadError}</p>
        </div>
      </div>
    );
  }

  const st = member.status || "ACTIVE";
  const statusMeta = STATUS_LABELS[st] || { label: st, color: "bg-slate-100 text-slate-600" };
  const memberName = member.name || [member.name1, member.name2].filter(Boolean).join(" ");

  return (
    <div className="p-8 space-y-6">
      {/* Breadcrumb */}
      <div>
        <Link href="/eegs" className="text-sm text-slate-500 hover:text-slate-700">Energiegemeinschaften</Link>
        <span className="text-slate-400 mx-2">/</span>
        <Link href={`/eegs/${eegId}`} className="text-sm text-slate-500 hover:text-slate-700">{eeg?.name || eegId}</Link>
        <span className="text-slate-400 mx-2">/</span>
        <Link href={`/eegs/${eegId}/members`} className="text-sm text-slate-500 hover:text-slate-700">Mitglieder</Link>
        <span className="text-slate-400 mx-2">/</span>
        <span className="text-sm text-slate-900 font-medium">{memberName}</span>
      </div>

      {/* Header */}
      <div className="flex items-start justify-between gap-4 flex-wrap">
        <div>
          <div className="flex items-center gap-3 flex-wrap">
            <h1 className="text-2xl font-bold text-slate-900">{memberName}</h1>
            <span className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium ${statusMeta.color}`}>
              {statusMeta.label}
            </span>
          </div>
          {member.mitglieds_nr && (
            <p className="text-sm text-slate-500 mt-1 font-mono">Nr. {member.mitglieds_nr}</p>
          )}
          {member.kundenkonto && (
            <p className="text-sm text-slate-500 mt-0.5 font-mono">Kundenkonto {member.kundenkonto}</p>
          )}
        </div>
        <div className="flex gap-2 flex-wrap">
          <Link
            href={`/eegs/${eegId}/members`}
            className="px-4 py-2 text-sm font-medium border border-slate-300 text-slate-700 rounded-lg hover:bg-slate-50 transition-colors"
          >
            ← Zurück
          </Link>
          <Link
            href={`/eegs/${eegId}/members/${memberId}/edit`}
            className="px-4 py-2 text-sm font-medium bg-blue-700 text-white rounded-lg hover:bg-blue-800 transition-colors"
          >
            Bearbeiten
          </Link>
          <a
            href={`/api/eegs/${eegId}/members/${memberId}/sepa-mandat`}
            target="_blank"
            rel="noopener noreferrer"
            className="px-4 py-2 text-sm font-medium bg-slate-100 text-slate-700 rounded-lg hover:bg-slate-200 transition-colors"
          >
            SEPA-Mandat
          </a>
          {(member.status === "ACTIVE" || member.status === "REGISTERED") && (
            <AustrittDialog
              eegId={eegId}
              memberId={memberId}
              memberName={memberName}
            />
          )}
        </div>
      </div>

      {/* Member details card */}
      <div className="bg-white rounded-xl border border-slate-200 p-6">
        <h2 className="text-base font-semibold text-slate-900 mb-4">Stammdaten</h2>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-x-8 gap-y-4">
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">Kundenkonto</p>
            <p className="text-sm font-mono text-slate-900">{member.kundenkonto || "—"}</p>
          </div>
          {eeg?.referral_enabled && member.referral_code && (
            <div>
              <p className="text-xs font-medium text-slate-500 mb-0.5">Empfehlungscode</p>
              <p className="text-sm font-mono text-slate-900">
                {member.referral_code.length === 8
                  ? `${member.referral_code.slice(0, 4)}-${member.referral_code.slice(4)}`
                  : member.referral_code}
              </p>
            </div>
          )}
          {member.titel && (
            <div>
              <p className="text-xs font-medium text-slate-500 mb-0.5">Titel</p>
              <p className="text-sm text-slate-900">{member.titel}</p>
            </div>
          )}
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">E-Mail</p>
            <p className="text-sm text-slate-900">{member.email || "—"}</p>
          </div>
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">Telefon</p>
            <p className="text-sm text-slate-900">{member.telefon || "—"}</p>
          </div>
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">IBAN</p>
            <p className="text-sm font-mono text-slate-900">{member.iban ? formatIBAN(member.iban) : "—"}</p>
          </div>
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">Kontoinhaber</p>
            <p className="text-sm text-slate-900">{member.kontoinhaber || <span className="text-slate-500">Mitglied selbst</span>}</p>
          </div>
          {member.bankname && (
            <div>
              <p className="text-xs font-medium text-slate-500 mb-0.5">Bank</p>
              <p className="text-sm text-slate-900">{member.bankname}</p>
            </div>
          )}
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">SEPA-Mandat vom</p>
            <p className="text-sm text-slate-900">
              {member.sepa_mandate_signed_at ? (
                <>
                  {new Date(member.sepa_mandate_signed_at).toLocaleDateString("de-AT", { timeZone: "UTC" })}
                  <span className="text-slate-500"> ({member.sepa_mandate_quelle === "manuell" ? "manuell erfasst" : "online bestätigt"})</span>
                </>
              ) : (
                <span className="text-slate-500">nicht erfasst (Anlagedatum gilt)</span>
              )}
            </p>
          </div>
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">Unternehmensrolle</p>
            <p className="text-sm text-slate-900">{(member.business_role && BUSINESS_ROLE_LABELS[member.business_role]) || member.business_role || "—"}</p>
          </div>
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">Adresse</p>
            <p className="text-sm text-slate-900">
              {[member.strasse, [member.plz, member.ort].filter(Boolean).join(" ")].filter(Boolean).join(", ") || "—"}
            </p>
          </div>
          <div>
            <p className="text-xs font-medium text-slate-500 mb-0.5">Beitrittsdatum</p>
            <p className="text-sm text-slate-900">{formatDate(member.beitritts_datum)}</p>
          </div>
          {member.austritts_datum && (
            <div>
              <p className="text-xs font-medium text-slate-500 mb-0.5">Austrittsdatum</p>
              <p className="text-sm text-slate-900">{formatDate(member.austritts_datum)}</p>
            </div>
          )}
          {member.uid_nummer && (
            <div>
              <p className="text-xs font-medium text-slate-500 mb-0.5">UID-Nummer</p>
              <p className="text-sm font-mono text-slate-900">{member.uid_nummer}</p>
            </div>
          )}
        </div>
      </div>

      {/* SEPA-Mandats-Historie (nur bei mind. einer archivierten IBAN-Änderung) */}
      {mandateHistory.length > 0 && (
        <div className="bg-white rounded-xl border border-slate-200 p-6">
          <h2 className="text-base font-semibold text-slate-900 mb-1">Mandats-Historie</h2>
          <p className="text-xs text-slate-500 mb-4">
            Archivierte SEPA-Mandate aus früheren IBAN-Änderungen (zu Nachweiszwecken aufbewahrt).
          </p>
          <div className="space-y-3">
            {mandateHistory.map((entry) => (
              <div key={entry.id} className="flex items-start gap-3 pl-3 border-l-2 border-slate-200">
                <div className="flex-1">
                  <p className="text-sm font-mono text-slate-900">{entry.iban ? formatIBAN(entry.iban) : "—"}</p>
                  <p className="text-xs text-slate-500 mt-0.5">
                    Archiviert am {formatDate(entry.archived_at)}
                    {entry.reason === "iban_change_admin" && " · manuell durch Admin geändert"}
                    {entry.reason === "iban_change_portal" && " · vom Mitglied über das Portal geändert"}
                  </p>
                  {entry.signed_at && (
                    <p className="text-xs text-slate-400 mt-0.5">
                      Mandat unterzeichnet am {formatDate(entry.signed_at)}
                      {entry.signed_ip && ` · IP ${entry.signed_ip}`}
                    </p>
                  )}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Tarifplan */}
      <div className="bg-white rounded-xl border border-slate-200 p-6">
        <div className="flex items-center justify-between mb-3 gap-2 flex-wrap">
          <h2 className="text-base font-semibold text-slate-900">Tarifplan</h2>
          <div className="flex items-center gap-2">
            <Link
              href={`/eegs/${eegId}/members/${memberId}/edit`}
              className="px-3 py-1.5 text-xs font-medium text-blue-700 bg-blue-50 rounded-lg hover:bg-blue-100 transition-colors"
            >
              Tarifplan zuweisen
            </Link>
            <Link
              href={`/eegs/${eegId}/members/${memberId}/tariff`}
              className="px-3 py-1.5 text-xs font-medium text-white bg-amber-700 rounded-lg hover:bg-amber-800 transition-colors"
            >
              Individualtarif verwalten
            </Link>
          </div>
        </div>
        <div className="mb-3">
          <p className="text-xs text-slate-500 mb-1">Gültiger Tarifplan</p>
          {effectiveTariff && effectiveTariff.source !== "none" ? (
            <div className="flex items-center gap-2 flex-wrap">
              <span className="text-sm font-medium text-slate-900">{effectiveTariff.name}</span>
              <span className={`text-xs px-1.5 py-0.5 rounded border font-medium ${
                effectiveTariff.source === "individual" ? "bg-amber-50 text-amber-700 border-amber-200"
                  : effectiveTariff.source === "assigned" ? "bg-blue-50 text-blue-700 border-blue-200"
                  : "bg-slate-100 text-slate-600 border-slate-200"
              }`}>
                {effectiveTariff.source === "individual" ? "Individualtarif"
                  : effectiveTariff.source === "assigned" ? "zugewiesen" : "Standardtarif"}
              </span>
            </div>
          ) : (
            <p className="text-sm text-slate-400">Kein Tarifplan aktiv — es gelten die flachen EEG-Preise.</p>
          )}
        </div>
        {overridePlan && (
          <div>
            <p className="text-xs text-slate-500 mb-2">Gebühren-Abweichungen vom EEG-Standard</p>
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-3 text-xs">
              {([
                ["free_kwh_override", "Freikontingent", "kWh"],
                ["discount_pct_override", "Rabatt", "%"],
                ["meter_fee_eur_override", "Fixgebühr", "EUR"],
                ["participation_fee_eur_override", "Mitgliedsbeitrag", "EUR"],
                ["zaehlpunkts_gebuehr_eur_override", "Zählpunktsgebühr", "EUR/ZP"],
                ["servicegebuehr_bezug_ct_kwh_override", "Servicegebühr Bezug", "ct/kWh"],
                ["servicegebuehr_einspeisung_ct_kwh_override", "Servicegebühr Einspeisung", "ct/kWh"],
              ] as const).map(([key, label, unit]) => {
                const val = overridePlan[key];
                return (
                  <div key={key}>
                    <p className="text-slate-500">{label}</p>
                    {val !== null && val !== undefined ? (
                      <p className="font-medium text-amber-700">{val} {unit}</p>
                    ) : (
                      <p className="text-slate-400">EEG-Standard</p>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>

      {/* Zusatzzähler — only shown when enabled in EEG-Einstellungen (Rechnungen-Tab) */}
      {eeg?.extra_meters_enabled && (
        <div className="bg-white rounded-xl border border-slate-200 p-6">
          <div className="flex items-center justify-between mb-3">
            <h2 className="text-base font-semibold text-slate-900">Zusatzzähler</h2>
            <Link
              href={`/eegs/${eegId}/members/${memberId}/extra-meters`}
              className="px-3 py-1.5 text-xs font-medium text-white bg-amber-700 rounded-lg hover:bg-amber-800 transition-colors"
            >
              Zusatzzähler verwalten
            </Link>
          </div>
          {extraMeters.length > 0 ? (
            <p className="text-sm text-slate-600">
              {extraMeters.filter((m) => m.status === "ACTIVE").length} aktiv von {extraMeters.length} insgesamt.
            </p>
          ) : (
            <p className="text-sm text-slate-400">Keine Zusatzzähler erfasst — manuell abgelesene Nebenzähler (z.B. Wärmepumpe).</p>
          )}
        </div>
      )}

      {/* Meter points */}
      <div className="bg-white rounded-xl border border-slate-200 overflow-hidden">
        <div className="px-6 py-4 border-b border-slate-200 flex items-center justify-between">
          <h2 className="text-base font-semibold text-slate-900">Zählpunkte</h2>
          <Link
            href={`/eegs/${eegId}/members/${memberId}/meter-points/new`}
            className="px-3 py-1.5 text-xs font-medium text-white bg-blue-700 rounded-lg hover:bg-blue-800 transition-colors"
          >
            + Zählpunkt
          </Link>
        </div>
        {!member.meter_points || member.meter_points.length === 0 ? (
          <div className="px-6 py-8 text-center text-sm text-slate-400">Keine Zählpunkte vorhanden.</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-slate-200 bg-slate-50">
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Zählpunkt-ID</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Richtung</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Typ</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Teilnahmefaktor</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Status</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Aktiv seit</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Abgemeldet am</th>
                  <th className="text-right px-6 py-3 font-medium text-slate-600">Aktionen</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {member.meter_points.map((mp) => (
                  <tr key={mp.id} className="hover:bg-slate-50 transition-colors">
                    <td className="px-6 py-3 font-mono text-xs text-slate-700">
                      <span className="flex items-center gap-1.5">
                        {mp.meter_id}
                        {mp.anlagenname && (
                          <span className="font-sans text-slate-900 font-medium">– {mp.anlagenname}</span>
                        )}
                        {mp.gap_alert_sent_at && (
                          <span
                            title={`Datenlücke: kein Reading seit ${new Date(mp.gap_alert_sent_at).toLocaleDateString("de-AT")}`}
                            className="inline-flex items-center justify-center w-4 h-4 rounded-full bg-orange-100 text-orange-600 flex-shrink-0"
                            aria-label="Datenlücke"
                          >
                            <svg viewBox="0 0 16 16" fill="currentColor" className="w-3 h-3">
                              <path d="M8 1a7 7 0 1 0 0 14A7 7 0 0 0 8 1zm0 3a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 8 4zm0 7.5a.75.75 0 1 1 0-1.5.75.75 0 0 1 0 1.5z"/>
                            </svg>
                          </span>
                        )}
                      </span>
                      {formatAddress(mp) && (
                        <span className="block mt-0.5 font-sans text-xs text-slate-500">{formatAddress(mp)}</span>
                      )}
                      {mp.umspannwerk && (
                        <span className="block mt-0.5 font-sans text-xs text-slate-500">Umspannwerk: {mp.umspannwerk}</span>
                      )}
                    </td>
                    <td className="px-6 py-3">
                      <span className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium ${
                        mp.direction === "CONSUMPTION" ? "bg-blue-50 text-blue-700" : "bg-green-50 text-green-700"
                      }`}>
                        {mp.direction === "CONSUMPTION" ? "Bezug" : mp.direction === "GENERATION" ? "Einspeisung" : mp.direction}
                      </span>
                    </td>
                    <td className="px-6 py-3 text-slate-600 text-xs">
                      {mp.generation_type || "—"}
                    </td>
                    <td className="px-6 py-3 text-xs text-slate-700">
                      {mp.participation_factor != null
                        ? `${mp.participation_factor}%`
                        : <span className="text-slate-300">—</span>}
                    </td>
                    <td className="px-6 py-3 text-xs">
                      <MeterPointStatusBadge
                        registriertSeit={mp.registriert_seit}
                        abgemeldetAm={mp.abgemeldet_am}
                        anmeldungStatus={mp.anmeldung_status}
                        abmeldungStatus={mp.abmeldung_status}
                      />
                    </td>
                    <td className="px-6 py-3 text-slate-600 text-xs">
                      {mp.registriert_seit
                        ? new Date(mp.registriert_seit).toLocaleDateString("de-AT")
                        : <span className="text-slate-300">—</span>}
                    </td>
                    <td className="px-6 py-3 text-xs">
                      {mp.abgemeldet_am
                        ? <span className="text-orange-600">{new Date(mp.abgemeldet_am).toLocaleDateString("de-AT")}</span>
                        : <span className="text-slate-300">—</span>}
                    </td>
                    <td className="px-6 py-3 text-right flex items-center justify-end gap-1">
                      <Link
                        href={`/eegs/${eegId}/members/${memberId}/meter-points/${mp.id}/edit`}
                        className="px-2 py-1 text-xs text-blue-700 hover:bg-blue-50 rounded transition-colors"
                      >
                        Bearbeiten
                      </Link>
                      <DeleteMeterPointButton
                        eegId={eegId}
                        meterPointId={mp.id}
                        meterId={mp.meter_id}
                        anmeldungStatus={mp.anmeldung_status}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Invoices */}
      <div className="bg-white rounded-xl border border-slate-200 overflow-hidden">
        <div className="px-6 py-4 border-b border-slate-200">
          <h2 className="text-base font-semibold text-slate-900">Rechnungen</h2>
          <p className="text-xs text-slate-500 mt-0.5">{invoices.length} Rechnungen gesamt</p>
        </div>
        {invoices.length === 0 ? (
          <div className="px-6 py-8 text-center text-sm text-slate-400">Keine Rechnungen vorhanden.</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-slate-200 bg-slate-50">
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Nr.</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Zeitraum</th>
                  <th className="text-right px-6 py-3 font-medium text-slate-600">Betrag</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Typ</th>
                  <th className="text-left px-6 py-3 font-medium text-slate-600">Status</th>
                  <th className="text-right px-6 py-3 font-medium text-slate-600">Aktionen</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {invoices
                  .sort((a, b) => new Date(b.period_start).getTime() - new Date(a.period_start).getTime())
                  .map((invoice) => {
                    const invStatus = INVOICE_STATUS[invoice.status?.toLowerCase()] || { label: invoice.status, cls: "bg-slate-100 text-slate-600" };
                    return (
                      <tr key={invoice.id} className="hover:bg-slate-50 transition-colors">
                        <td className="px-6 py-3 text-slate-400 font-mono text-xs">
                          {invoice.invoice_number ? `#${invoice.invoice_number}` : invoice.id.slice(0, 8)}
                        </td>
                        <td className="px-6 py-3 text-slate-600 text-xs whitespace-nowrap">
                          {formatDate(invoice.period_start)} – {formatDate(invoice.period_end)}
                        </td>
                        <td className="px-6 py-3 text-right font-medium text-slate-900">
                          {formatCurrency(invoice.total_amount)}
                        </td>
                        <td className="px-6 py-3">
                          {invoice.document_type === "credit_note" ? (
                            <span className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-purple-50 text-purple-700">Gutschrift</span>
                          ) : (
                            <span className="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-slate-100 text-slate-600">Rechnung</span>
                          )}
                        </td>
                        <td className="px-6 py-3">
                          <span className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium ${invStatus.cls}`}>
                            {invStatus.label}
                          </span>
                        </td>
                        <td className="px-6 py-3 text-right">
                          {invoice.pdf_path && (
                            <a
                              href={`/api/eegs/${eegId}/invoices/${invoice.id}/pdf`}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="px-2 py-1 text-xs font-medium text-slate-700 bg-slate-100 rounded hover:bg-slate-200 transition-colors"
                            >
                              PDF
                            </a>
                          )}
                        </td>
                      </tr>
                    );
                  })}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}

