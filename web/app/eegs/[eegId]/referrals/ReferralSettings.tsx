"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";

interface Props {
  eegId: string;
  enabled: boolean;
  bonusEur: number;
}

export default function ReferralSettings({ eegId, enabled: initialEnabled, bonusEur }: Props) {
  const router = useRouter();
  const [enabled, setEnabled] = useState(initialEnabled);
  const [amount, setAmount] = useState(String(bonusEur));
  const [saving, setSaving] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  async function save() {
    setSaving(true);
    setMsg(null);
    try {
      const res = await fetch(`/api/eegs/${eegId}/referrals/settings`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ enabled, bonus_eur: parseFloat(amount.replace(",", ".")) || 0 }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        setMsg({ ok: false, text: (data as { error?: string }).error || "Speichern fehlgeschlagen." });
        return;
      }
      setMsg({ ok: true, text: "Gespeichert." });
      router.refresh();
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="bg-white rounded-xl border border-slate-200 mb-6">
      <div className="px-5 py-4 border-b border-slate-100">
        <h2 className="text-sm font-semibold text-slate-900">Einstellungen</h2>
      </div>
      <div className="px-5 py-4 space-y-4">
        <label className="flex items-start gap-3 cursor-pointer">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} className="mt-1" />
          <span>
            <span className="text-sm font-medium text-slate-900">Mitglieder werben Mitglieder aktiv</span>
            <span className="block text-xs text-slate-500 mt-0.5">
              Aus: Mitglieder sehen im Portal keinen Einladungslink, Empfehlungscodes im Beitrittsformular werden
              ignoriert und es können keine neuen Prämien vergeben werden. Bereits vergebene Prämien werden weiterhin
              verrechnet.
            </span>
          </span>
        </label>
        <div>
          <label className="block text-sm font-medium text-slate-700 mb-1">Standard-Prämie</label>
          <div className="relative max-w-xs">
            <input
              type="number"
              step="0.01"
              min="0"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              className="w-full rounded-lg border border-slate-300 px-3 py-2 pr-12 text-sm"
            />
            <span className="absolute right-3 top-1/2 -translate-y-1/2 text-slate-400 text-sm">EUR</span>
          </div>
          <p className="text-xs text-slate-500 mt-1">
            Wird beim Vergeben vorausgefüllt (pro Vergabe änderbar) und im Portal angezeigt. Die Prämie wird als
            USt-freier Betrag am Ende der nächsten Rechnung des werbenden Mitglieds abgezogen.
          </p>
        </div>
        <div className="flex items-center gap-3">
          <button
            onClick={save}
            disabled={saving}
            className="px-4 py-2 text-sm font-medium rounded-lg bg-slate-900 text-white hover:bg-slate-700 disabled:opacity-50"
          >
            {saving ? "Speichern…" : "Speichern"}
          </button>
          {msg && <span className={`text-sm ${msg.ok ? "text-green-700" : "text-red-600"}`}>{msg.text}</span>}
        </div>
      </div>
    </div>
  );
}
