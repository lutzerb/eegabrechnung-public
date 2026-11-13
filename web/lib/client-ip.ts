/**
 * Ermittelt die IP des ursprünglichen Aufrufers für die Weitergabe an die Go-API.
 *
 * Hintergrund: Die öffentlichen Onboarding-Endpunkte der API sind ratenbegrenzt
 * (5 Anfragen pro Minute und IP, gemeinsam für submit, verify-email, resend-token und
 * manual-confirm). Diese Route-Handler laufen serverseitig im Web-Container; ruft die
 * API sie ohne IP-Header auf, sieht sie für jeden Besucher dieselbe Adresse — nämlich
 * die Pod-IP des Web-Containers. Aus der Begrenzung pro Person wird dann eine
 * gemeinsame Obergrenze über alle EEGs hinweg, und bei mehreren gleichzeitigen
 * Anmeldungen bekommt der sechste Aufruf ein 429.
 *
 * Warum `x-real-ip` Vorrang hat: ingress-nginx setzt diesen Header auf `$remote_addr`
 * und überschreibt dabei einen vom Client mitgeschickten Wert. `x-forwarded-for` wird
 * dagegen mit `$proxy_add_x_forwarded_for` an eine vom Client gelieferte Liste hinten
 * angehängt — dort ist nur der **letzte** Eintrag vertrauenswürdig, der erste ist frei
 * wählbar. Deshalb wird von hinten gelesen.
 *
 * Die Go-Seite wertet dieselbe Reihenfolge aus, siehe
 * `api/internal/middleware/ratelimit.go`.
 */
export function clientIP(request: Request): string {
  // Cloudflare (Tunnel) setzt die Besucher-Adresse selbst; hat Vorrang wie in der Go-API.
  const cf = request.headers.get("cf-connecting-ip");
  if (cf && cf.trim() !== "") return cf.trim();

  const real = request.headers.get("x-real-ip");
  if (real && real.trim() !== "") return real.trim();

  const xff = request.headers.get("x-forwarded-for");
  if (xff) {
    const parts = xff.split(",");
    const last = parts[parts.length - 1]?.trim();
    if (last) return last;
  }

  return "unknown";
}

/**
 * Header für Aufrufe an die Go-API, damit deren Rate-Limits je Besucher statt je Web-Container
 * zählen (die API wertet `X-Real-IP` nur mit `TRUST_PROXY_IP_HEADERS=true` aus).
 */
export function forwardedIPHeaders(request: Request): Record<string, string> {
  return { "X-Real-IP": clientIP(request) };
}
