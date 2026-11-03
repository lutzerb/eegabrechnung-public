"use client";

import { useEffect, useMemo, useState } from "react";
import { useSession } from "next-auth/react";
import type { Member } from "@/lib/api";

interface Props {
  eegId: string;
  schedule: { id: string; name: string; is_default?: boolean };
  // called after a successful assignment so the plan list can refresh its counters
  onAssigned?: () => void;
}

const SOURCE_LABEL: Record<string, string> = {
  individual: "Individualtarif",
  assigned: "zugewiesen",
  default: "Standardtarif",
  none: "kein Plan",
};

export default function TariffMemberAssign({ eegId, schedule, onAssigned }: Props) {
  const { data: session } = useSession();
  const [members, setMembers] = useState<Member[]>([]);
  const [loading, setLoading] = useState(true);
  const [q, setQ] = useState("");
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  // The Standardtarif is "assigned" by clearing the explicit assignment (null).
  const targetId = schedule.is_default ? null : schedule.id;
  const headers = { Authorization: `Bearer ${session?.accessToken ?? ""}`, "Content-Type": "application/json" };

  async function load() {
    setLoading(true);
    try {
      const res = await fetch(`/api/eegs/${eegId}/members`, { headers });
      const data = await res.json();
      setMembers(Array.isArray(data) ? data : []);
    } catch {
      setMembers([]);
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    if (!session?.accessToken) return;
    setPicked(new Set());
    setMsg(null);
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [eegId, schedule.id, session?.accessToken]);

  const visible = useMemo(() => {
    const s = q.trim().toLowerCase();
    return members.filter(
      (m) => !s || (m.name || "").toLowerCase().includes(s) || (m.mitglieds_nr || "").toLowerCase().includes(s) || (m.email || "").toLowerCase().includes(s)
    );
  }, [members, q]);

  const hasPlan = (m: Member) =>
    schedule.is_default ? !m.tariff_schedule_id : m.tariff_schedule_id === schedule.id;
  const open = visible.filter((m) => !hasPlan(m));

  function toggle(id: string, on: boolean) {
    setPicked((prev) => {
      const next = new Set(prev);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  async function assign(ids: string[] | "all") {
    const n = ids === "all" ? members.length : ids.length;
    if (n === 0) return;
    const who = ids === "all" ? `ALLEN ${n} Mitgliedern` : `${n} Mitglied(ern)`;
    if (!confirm(`Tarifplan „${schedule.name}“ ${who} zuweisen? Bisherige Zuweisungen dieser Mitglieder werden überschrieben.`)) return;
    setBusy(true);
    setMsg(null);
    try {
      const res = await fetch(`/api/eegs/${eegId}/members/bulk-tariff-plan`, {
        method: "POST",
        headers,
        body: JSON.stringify({ tariff_schedule_id: targetId, ...(ids === "all" ? { all: true } : { member_ids: ids }) }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setMsg({ ok: false, text: data.error || "Zuweisung fehlgeschlagen." });
      } else {
        setMsg({ ok: true, text: `${data.updated_count} Mitglied(er) zugewiesen.` });
        setPicked(new Set());
        await load();
        onAssigned?.();
      }
    } catch {
      setMsg({ ok: false, text: "Zuweisung fehlgeschlagen." });
    } finally {
      setBusy(false);
    }
  }

  const btn = "px-3 py-1.5 text-xs font-medium rounded-lg transition-colors disabled:opacity-50";
  return (
    <div className="mb-6 rounded-lg border border-slate-200 p-4">
      <p className="text-sm font-medium text-slate-900 mb-1">Mitgliedern zuweisen</p>
      <p className="text-xs text-slate-500 mb-3">
        {schedule.is_default
          ? "Hebt die Zuweisung der gewählten Mitglieder auf – sie rechnen dann wieder nach dem Standardtarif ab."
          : "Weist diesen Plan den gewählten Mitgliedern zu. Ein Individualtarif eines Mitglieds hat weiterhin Vorrang."}
      </p>
      <div className="flex flex-wrap items-center gap-2 mb-2">
        <input
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="Mitglied suchen…"
          className="flex-1 min-w-[160px] px-3 py-1.5 border border-slate-300 rounded-lg text-sm text-slate-900"
        />
        <button type="button" onClick={() => setPicked(new Set(open.map((m) => m.id)))} className={`${btn} border border-slate-300 text-slate-700 hover:bg-slate-50`}>
          Alle ohne diesen Plan wählen ({open.length})
        </button>
        <button type="button" onClick={() => setPicked(new Set())} className={`${btn} text-slate-500 hover:bg-slate-100`}>
          Auswahl aufheben
        </button>
      </div>
      <div className="max-h-64 overflow-y-auto border border-slate-200 rounded-lg divide-y divide-slate-100">
        {loading ? (
          <p className="p-4 text-sm text-slate-400 text-center">Lade Mitglieder…</p>
        ) : visible.length === 0 ? (
          <p className="p-4 text-sm text-slate-400 text-center">Keine Mitglieder gefunden.</p>
        ) : (
          visible.map((m) => (
            <label key={m.id} className="flex items-center gap-3 px-3 py-2 text-sm hover:bg-slate-50 cursor-pointer">
              <input type="checkbox" checked={picked.has(m.id)} onChange={(e) => toggle(m.id, e.target.checked)} />
              <span className="flex-1 truncate text-slate-900">{m.name}</span>
              <span className={`text-xs ${hasPlan(m) ? "text-emerald-700" : "text-slate-500"}`}>
                {hasPlan(m) ? "hat diesen Plan" : m.effective_tariff ? `${m.effective_tariff.name} (${SOURCE_LABEL[m.effective_tariff.source] ?? ""})` : ""}
              </span>
            </label>
          ))
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2 mt-3">
        <button type="button" disabled={busy || picked.size === 0} onClick={() => assign(Array.from(picked))} className={`${btn} bg-blue-700 text-white hover:bg-blue-800`}>
          Auf {picked.size} ausgewählte anwenden
        </button>
        <button type="button" disabled={busy || members.length === 0} onClick={() => assign("all")} className={`${btn} border border-blue-700 text-blue-700 hover:bg-blue-50`}>
          Allen {members.length} Mitgliedern zuweisen
        </button>
        {msg && <span className={`text-xs ${msg.ok ? "text-green-700" : "text-red-700"}`}>{msg.text}</span>}
      </div>
    </div>
  );
}
