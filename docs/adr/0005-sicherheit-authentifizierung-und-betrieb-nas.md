# ADR 0005: Sicherheit, Authentifizierung und Rootless-Podman-Betrieb hinter Traefik

- **Status:** Akzeptiert
- **Datum:** 2026-12-20

## Kontext

Der zentrale Server läuft auf dem Heim-NAS in **Podman Rootless** hinter einem bereits vorhandenen **Traefik**-Reverse-Proxy. Über den Server können Bildschirmzeiten geändert, Bonuszeit vergeben und Rechner gesperrt werden. Sicherheitsmängel, wie sie bei manchen Community-Tools auftreten (fehlender CSRF-Schutz, kein Login-Rate-Limiting, unverschlüsselte Default-Secrets, Root-Container), sollen von Anfang an vermieden werden.

## Entscheidung

### 1. Rootless-Podman-Container hinter Traefik
- **Multi-Stage-`Containerfile`:** Build im `golang`-Image mit `CGO_ENABLED=0`, Runtime in einem minimalen Non-Root-Image (`gcr.io/distroless/static-debian12:nonroot` oder `scratch` mit non-root UID `65532`).
- **Härtung im Podman-Quadlet (`screentime.container`):**
  - `ReadOnly=true` (Root-Dateisystem nur lesbar)
  - `DropCapability=ALL`
  - `NoNewPrivileges=true`
  - `UserNS=keep-id:uid=65532,gid=65532` (Non-Root UID `65532` im Container, direkt auf den Host-Benutzer gemappt für saubere Dateirechte/Backups)
  - Einziges beschreibbares Volume: `~/containers/screentime/data:/data:Z` (enthält `screentime.db` mit Modus `0600`), Konfiguration in `~/containers/screentime/.env` (`0600`).
- **Traefik-Integration:**
  - Traefik terminiert TLS (HTTPS) und leitet intern per HTTP an Port `8080` weiter.
  - Der Server bindet intern an `:8080`, unterstützt `TRUST_PROXY=true` (wertet `X-Forwarded-Proto` für `Secure`-Cookies aus) und setzt bei SSE-Antworten `Cache-Control: no-cache` sowie `X-Accel-Buffering: no`.
  - Empfohlene Erreichbarkeit: Internes Heimnetz (bzw. per VPN wie WireGuard/Tailscale); dank TLS + Auth + Rate-Limiting auch hinter einem öffentlich erreichbaren Traefik-Host gehärtet.

### 2. Eltern-Authentifizierung (Web-UI)
- **Passwort-Hashing:** **Argon2id** (`golang.org/x/crypto/argon2`) mit zufälligem Salt pro Benutzer.
- **Ersteinrichtung:** Beim ersten Start ohne Admin-Konto wird entweder per Umgebungsvariable/CLI ein Admin angelegt oder genau einmalig ein Setup-Formular freigeschaltet (gesperrt, sobald ein Admin existiert).
- **Weitere Eltern-Konten:** Können nach der Ersteinrichtung in den Einstellungen angelegt und gelöscht werden; das aktuelle und das letzte Konto sind vor Löschung geschützt (siehe [ADR 0008](0008-eltern-konten-verwaltung.md)).
- **Sessions & Cookies:**
  - Serverseitige zufällige Session-IDs (32 Byte `crypto/rand`, SHA-256-gehasht in SQLite gespeichert) – sofortige Invalidierung bei Logout oder Passwortänderung.
  - Cookie-Flags: `HttpOnly`, `SameSite=Lax`, `Secure` (automatisch aktiv bei HTTPS / `X-Forwarded-Proto: https`).
- **CSRF-Schutz:** Jedes zustandsändernde HTML-Formular (`POST`) validiert ein kryptografisches CSRF-Token (gebunden an die Session) plus `Origin`/`Sec-Fetch-Site`-Prüfung.
- **Brute-Force-Schutz:** Eingebautes In-Memory-Rate-Limiting auf `POST /login` (z. B. max. 5 Fehlversuche pro IP/Minute mit exponentieller Verzögerung).
- **Zwei-Faktor-Authentifizierung:** Optionales TOTP pro Eltern-Konto mit Wiederherstellungscodes (siehe [ADR 0009](0009-totp-2fa.md)).

### 3. Client-Authentifizierung (Kinderrechner → Server)
- Jeder Kinderrechner erhält beim Anlegen im Web-UI einen individuellen, kryptografisch zufälligen **Bearer-Token** (32 Byte, Base64URL).
- Der Token wird **einmalig** im Web-UI angezeigt; auf dem Server wird ausschließlich sein **SHA-256-Hash** gespeichert (Vergleich in konstanter Zeit via `subtle.ConstantTimeCompare`).
- Auf dem Kinderrechner liegt der Token in `/etc/screentime/token` mit Rechten `0600` (Besitzer `_screentime:_screentime`), sodass Kinderkonten ihn nicht auslesen können.
- Ein kompromittierter oder ausgemusterter Kinderrechner kann im Web-UI mit einem Klick widerrufen/rotiert werden, ohne andere Rechner zu beeinflussen.

### 4. Kein Remote-Update / keine Code-Ausführung
Der Server bietet bewusst **keine** Funktion an, um Befehle oder Updates auf den Kinderrechnern auszuführen. Client-Updates erfolgen ausschließlich kontrolliert durch den Administrator auf den jeweiligen Rechnern.

## Betrachtete Alternativen

1. **JWT-Tokens für die Web-UI statt serverseitiger Sessions:**
   - *Nachteil:* Keine triviale Sofort-Invalidierung ohne DB-Lookup; da ohnehin SQLite lokal im selben Prozess liegt, sind serverseitige Sessions einfacher und sicherer.
2. **Automatisches mDNS-Pairing statt statischem Client-Token:**
   - *Nachteil:* mDNS funktioniert in Rootless-Podman mit Bridge-Networking (Standard bei Traefik-Setups) nicht zuverlässig und erhöht die Komplexität. Bei wenigen Familien-PCs ist das einmalige Eintragen eines Tokens pro Rechner einfacher, deterministischer und sicherer.

## Konsequenzen

- **Positiv:**
  - Sehr kleine Angriffsfläche sowohl auf dem NAS (Read-Only Non-Root-Container) als auch auf den Clients.
  - Keine hartcodierten Standard-Passwörter oder Platzhalter-Secrets nötig (Session-Keys werden sicher generiert oder per Env vorgegeben).
  - Funktioniert nahtlos in Rootless-Podman hinter Traefik ohne `network_mode: host`.
- **Negativ:**
  - Jeder neue Kinderrechner erfordert einmaliges Kopieren seines Bearer-Tokens in `/etc/screentime/token` (akzeptabel bei typischerweise 1–5 Rechnern).
