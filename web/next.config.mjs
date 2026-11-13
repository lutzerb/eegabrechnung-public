/** @type {import('next').NextConfig} */
// Schutz-Header für alle Seiten und Proxy-Antworten (die Go-API setzt ihre eigenen).
// Eine Script-CSP ist bewusst nicht dabei: Next.js nutzt Inline-Skripte, das braucht Nonces.
const baseHeaders = [
  { key: "X-Content-Type-Options", value: "nosniff" },
  { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
  { key: "Strict-Transport-Security", value: "max-age=31536000" },
  { key: "Permissions-Policy", value: "camera=(), microphone=(), geolocation=(), payment=()" },
];
const csp = (frameAncestors) =>
  `frame-ancestors ${frameAncestors}; base-uri 'self'; form-action 'self'; object-src 'none'`;

const nextConfig = {
  output: "standalone",
  async headers() {
    return [
      { source: "/:path*", headers: baseHeaders },
      // Seiten dürfen nicht fremd eingebettet werden (Clickjacking) …
      {
        source: "/((?!onboarding(?:/|$)).*)",
        headers: [
          { key: "X-Frame-Options", value: "SAMEORIGIN" },
          { key: "Content-Security-Policy", value: csp("'self'") },
        ],
      },
      // … außer dem öffentlichen Beitrittsformular, das EEGs auf ihrer Website einbetten.
      {
        source: "/onboarding/:path*",
        headers: [{ key: "Content-Security-Policy", value: csp("*") }],
      },
    ];
  },
  // App-Schnittstelle: App-Links für iOS und Android (Inhalt kommt aus der API-Umgebung).
  async rewrites() {
    return [
      { source: "/.well-known/apple-app-site-association", destination: "/api/well-known/aasa" },
      { source: "/.well-known/assetlinks.json", destination: "/api/well-known/assetlinks" },
    ];
  },
};

export default nextConfig;
