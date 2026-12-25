# Sicherheit & sicherer Betrieb / Security & Secure Operation

Stand / Last updated: 2026-12-25

## Deutsch

`screentime` ist für den selbst gehosteten Betrieb im Heimnetz gedacht. Die Anwendung bringt mehrere Schutzmechanismen mit (Argon2id-Passwort-Hashes, serverseitige Sessions, CSRF-Schutz, Login-Rate-Limiting, gehashte Client-/API-Tokens, optionale TOTP-2FA), ein sicherer Betrieb hängt aber zusätzlich von der Umgebung ab.

### Netzwerk & HTTPS

- Die Web-UI **ausschließlich über HTTPS** betreiben (z. B. hinter Traefik mit gültigem TLS-Zertifikat).
- Den Container-Port `8080` **nicht direkt** ins LAN oder Internet veröffentlichen. Sonst können Passwörter im Klartext übertragen werden, und `X-Forwarded-For`/`X-Forwarded-Proto`-Header lassen sich fälschen (Rate-Limit-Bypass, falsche `Secure`-Cookie-Erkennung).
- `SCREENTIME_TRUST_PROXY=true` nur setzen, wenn tatsächlich ein Reverse Proxy (Traefik) davorsteht und der Container nicht direkt erreichbar ist. Bei direktem Zugriff `SCREENTIME_TRUST_PROXY=false` verwenden.
- Den Zugriff auf LAN und/oder vertrauenswürdiges VPN beschränken; öffentliche Exposition nur mit zusätzlicher Absicherung (z. B. vorgeschalteter Authentifizierung, Firewall-Regeln, aktuellen Patches).

### Eltern-Konten & Anmeldung

- Für jedes Eltern-Konto ein **eigenes, starkes Passwort** (mindestens 12–16 Zeichen, Passwortmanager) verwenden; die Code-Mindestlänge von 8 Zeichen ist nur ein Minimum.
- **TOTP-2FA** für alle Eltern-Konten aktivieren und die Wiederherstellungscodes sicher offline aufbewahren.
- Kein Konto gemeinsam nutzen; bei Verdacht auf Kompromittierung Passwort ändern bzw. Konto löschen.
- Das aktuell angemeldete Konto und das letzte verbleibende Eltern-Konto können nicht gelöscht werden. Beim Löschen eines Kontos werden dessen aktive Sitzungen sofort ungültig.
- Sessions laufen standardmäßig 14 Tage; Logout, Passwortänderung und Kontolöschung invalidieren Sitzungen. Bei höherem Schutzbedarf die Session-Dauer im Code verkürzen.
- Der Login-Rate-Limiter arbeitet **in-memory** und wird bei einem Neustart zurückgesetzt; er ist kein dauerhaftes Account-Lockout. Starke Passwörter und HTTPS bleiben daher wichtig.

### E-Mail-Versand, Einladungen & Passwort-Reset

- Der E-Mail-Versand ist optional und wird ausschließlich über `SCREENTIME_SMTP_*`-Umgebungsvariablen in der `chmod 600` geschützten `.env` konfiguriert; SMTP-Zugangsdaten gehören nicht ins Repository oder in Logs. Bei nicht konfiguriertem SMTP sind Einladungs- und Reset-Funktionen deaktiviert.
- `SCREENTIME_PUBLIC_URL` muss die tatsächliche externe Basis-URL enthalten (z. B. `https://screentime.home.sindz.de`). E-Mail-Links werden ausschließlich daraus gebaut, nie aus dem `Host`-Header, um Host-Header-Injection/Phishing-Links zu verhindern.
- SMTP möglichst mit `SCREENTIME_SMTP_TLS=starttls` (Port 587) oder `tls` (implizites TLS, z. B. Port 465) betreiben. `none` nur für ein vertrauenswürdiges lokales Relay verwenden; Zugangsdaten werden nur nach TLS-Aushandlung per AUTH PLAIN übertragen.
- Einladungs- (7 Tage) und Passwort-Reset-Tokens (1 Stunde) sind zufällige 256-Bit-Werte, werden nur als SHA-256-Hash in SQLite gespeichert, sind einmalig verwendbar und laufen ab. Ein erneuter Reset-Request ersetzt den vorherigen Link.
- Eingeladene Konten haben bis zur Annahme kein nutzbares Passwort und können sich nicht anmelden. Ein Passwort-Reset invalidiert alle Sessions des Kontos, entfernt offene Einladungs-/Reset-Tokens, deaktiviert TOTP aber nicht (ein Login benötigt weiterhin den zweiten Faktor).
- `POST /forgot-password` antwortet für existierende und nicht existierende Adressen identisch (keine Konten-Enumeration) und wird pro IP begrenzt. Fehlermeldungen verraten nicht, ob eine Adresse existiert; Versandfehler werden nur serverseitig geloggt.
- E-Mail-Adressen können nur nach Eingabe des aktuellen Passworts geändert werden; Adressen sind über einen partiellen Unique-Index eindeutig. E-Mail-Adressen, Links und SMTP-Zugangsdaten werden nicht geloggt.
- Wer E-Mail-Versand nicht benötigt, sollte `SCREENTIME_SMTP_HOST` leer lassen/auskommentieren. Bei externem SMTP-Anbieter sieht dieser Empfängeradresse, Benutzername und Einladungs-/Reset-Link; die `.env` und Backups entsprechend schützen.

### API-Tokens & Clients

- API-Tokens (z. B. für Home Assistant) sind mächtige Admin-Tokens: nur bei Bedarf anlegen, getrennt speichern und bei Verdacht sofort widerrufen.
- Client-Bearer-Tokens werden nur gehasht gespeichert und einmalig angezeigt. Bei Verlust oder Neuinstallation des Rechners den Token über **Rechner → Token rotieren** erneuern.
- Die Client-Agenten laufen unprivilegiert als `_screentime` mit schmaler Polkit-Regel, Fail-Open-PAM und Schutz für `UID < 1000` sowie `sudo`/`wheel`/`admin`. Lokale `sudo`-/Admin-Konten können den Agenten naturgemäß verwalten oder umgehen.

### Daten & Backups

- Die SQLite-Datenbank enthält Eltern-Benutzernamen, optionale E-Mail-Adressen, Passwort-Hashes, TOTP-Geheimnisse (im Klartext, Dateirechte `0600`), gehashte Wiederherstellungscodes, gehashte Einladungs-/Reset-Tokens, Kind-Namen, Linux-Benutzernamen, Rechnernamen und Nutzungszeiten. Sie ist **nicht at-rest verschlüsselt** – Datenträgerverschlüsselung bzw. sichere Backups verwenden.
- Backups der Datenbank (`/data/screentime.db`) und der Konfiguration (`~/containers/screentime/.env`) nur verschlüsselt und zugriffsgeschützt ablegen.
- Keine unnötigen Daten dauerhaft aufbewahren; nicht mehr benötigte Profile, Rechner und Tokens löschen.

### Weitere Härtung

- Betriebssystem, Container-Image, Traefik und Clients regelmäßig aktualisieren.
- Die CSP der Web-UI erlaubt `unsafe-inline` für Scripts/Styles (durch Inline-Templates/Theme-Umschaltung bedingt); das ist kein Ersatz für sorgfältige XSS-Vermeidung, `html/template` escaped jedoch standardmäßig.
- Die Oberfläche ist nur mit aktiven grafischen Sitzungen für Desktop-Benachrichtigungen relevant; das ist kein Sicherheitsmerkmal.
- `screentime` ist ein technisches Hilfsmittel und kein Ersatz für elterliche Begleitung. Bei physischem Zugriff auf Hardware oder Admin-Rechten auf den Kinderrechnern sind technische Sperren grundsätzlich umgehbar.

### Passkeys / WebAuthn

Passkeys sind derzeit **nicht implementiert**; TOTP ist der verfügbare zweite Faktor. Eine spätere Passkey-Ergänzung erfordert eine WebAuthn-Bibliothek (z. B. `go-webauthn/webauthn`), die exakte RP-ID-/Origin-Konfiguration (`screentime.home.sindz.de` / `https://screentime.home.sindz.de`), HTTPS, neue Tabellen für Credentials/Challenges, Browser-JS für `navigator.credentials.create/get`, zusätzliche Tests und einen verbleibenden Passwort-/TOTP-Fallback, um Aussperrung zu vermeiden.

## English

`screentime` is designed for self-hosted operation in a home network. The application includes multiple protections (Argon2id password hashes, server-side sessions, CSRF protection, login rate limiting, hashed client/API tokens, optional TOTP 2FA, and optional email invitations/password resets with hashed single-use tokens), but secure operation also depends on the environment.

### Network & HTTPS

- Serve the web UI **only over HTTPS** (e.g. behind Traefik with a valid TLS certificate).
- Do **not** expose container port `8080` directly to the LAN or internet. Otherwise credentials could be transmitted in plaintext and `X-Forwarded-For`/`X-Forwarded-Proto` headers could be spoofed (rate-limit bypass, incorrect `Secure` cookie detection).
- Only set `SCREENTIME_TRUST_PROXY=true` when a reverse proxy (Traefik) is actually in front and the container is not directly reachable. Use `SCREENTIME_TRUST_PROXY=false` for direct access.
- Restrict access to the LAN and/or a trusted VPN; only expose publicly with additional protection (upstream authentication, firewall rules, current patches).

### Parent Accounts & Authentication

- Use a **unique, strong password** for every parent account (at least 12–16 characters, password manager); the code minimum of 8 characters is only a lower bound.
- Enable **TOTP 2FA** for all parent accounts and store recovery codes securely offline.
- Do not share accounts; change the password or delete the account if compromise is suspected.
- The currently signed-in account and the last remaining parent account cannot be deleted. Deleting an account immediately invalidates its active sessions.
- Sessions last 14 days by default; logout, password change, and account deletion invalidate sessions. Shorten the session duration in code for higher security requirements.
- The login rate limiter is **in-memory** and resets on restart; it is not a persistent account lockout. Strong passwords and HTTPS remain essential.

### Email Delivery, Invitations & Password Reset

- Email delivery is optional and configured exclusively through `SCREENTIME_SMTP_*` environment variables in the `chmod 600` `.env`; SMTP credentials must not be committed or logged. Without `SCREENTIME_SMTP_HOST`, invitation and reset features are disabled.
- `SCREENTIME_PUBLIC_URL` must contain the actual external base URL (e.g. `https://screentime.home.sindz.de`). Email links are built only from it, never from the `Host` header, to prevent host-header injection/phishing links.
- Prefer `SCREENTIME_SMTP_TLS=starttls` (port 587) or `tls` (implicit TLS, e.g. port 465). Use `none` only with a trusted local relay; credentials are sent via AUTH PLAIN only after TLS negotiation.
- Invitation (7 days) and password reset (1 hour) tokens are random 256-bit values stored only as SHA-256 hashes in SQLite, are single-use, and expire. A new reset request replaces the previous link.
- Invited accounts have no usable password until accepted and cannot sign in. Password reset invalidates all sessions of the account, removes pending invitation/reset tokens, but does not disable TOTP (logging in still requires the second factor).
- `POST /forgot-password` responds identically for existing and non-existing addresses (no account enumeration) and is rate-limited per IP. Error messages do not reveal whether an address exists; delivery failures are logged server-side only.
- Email addresses can only be changed after entering the current password; addresses are unique via a partial unique index. Email addresses, links, and SMTP credentials are never logged.
- If email delivery is not needed, leave `SCREENTIME_SMTP_HOST` empty/commented out. With an external SMTP provider, that provider sees recipient address, username, and invitation/reset link; protect `.env` and backups accordingly.

### API Tokens & Clients

- API tokens (e.g. for Home Assistant) are powerful admin tokens: create only when needed, store separately, and revoke immediately on suspicion.
- Client bearer tokens are stored only as hashes and shown once. If a computer is lost or reinstalled, rotate the token under **Computers → Rotate token**.
- Client agents run unprivileged as `_screentime` with a narrow Polkit rule, fail-open PAM, and protection for `UID < 1000` and `sudo`/`wheel`/`admin`. Local `sudo`/admin accounts can naturally manage or bypass the agent.

### Data & Backups

- The SQLite database contains parent usernames, optional email addresses, password hashes, TOTP secrets (plaintext, file mode `0600`), hashed recovery codes, hashed invitation/reset tokens, child names, Linux usernames, computer names, and usage times. It is **not encrypted at rest** – use disk encryption and secure backups.
- Store backups of the database (`/data/screentime.db`) and configuration (`~/containers/screentime/.env`) encrypted and access-protected.
- Do not retain unnecessary data; delete profiles, computers, and tokens that are no longer needed.

### Further Hardening

- Keep the OS, container image, Traefik, and clients up to date.
- The web UI CSP allows `unsafe-inline` for scripts/styles (due to inline templates/theme handling); this is not a substitute for careful XSS prevention, though `html/template` escapes by default.
- `screentime` is a technical aid and not a substitute for parental supervision. With physical access to hardware or admin rights on the child computers, technical restrictions can fundamentally be bypassed.

### Passkeys / WebAuthn

Passkeys are **not implemented** yet; TOTP is the available second factor. Adding passkeys later requires a WebAuthn library (e.g. `go-webauthn/webauthn`), exact RP ID/origin configuration (`screentime.home.sindz.de` / `https://screentime.home.sindz.de`), HTTPS, new tables for credentials/challenges, browser JS for `navigator.credentials.create/get`, additional tests, and a remaining password/TOTP fallback to avoid lockout.
