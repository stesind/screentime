# ADR 0009: Zwei-Faktor-Authentifizierung per TOTP

- **Status:** Akzeptiert
- **Datum:** 2026-12-25

## Kontext

Eltern-Konten schützen die Bildschirmzeit-Steuerung und können Profile, Rechner, API-Tokens sowie weitere Eltern-Konten verwalten. Ein einzelnes Passwort ist für diesen Zugriff langfristig zu schwach, insbesondere wenn die Web-UI aus dem LAN oder per VPN erreichbar ist. Passkeys/WebAuthn würden eine neue Abhängigkeit, Client-JavaScript-Logik und eine exakte Origin-/RP-ID-Konfiguration erfordern; TOTP ist dagegen mit der Standardbibliothek umsetzbar und mit jeder gängigen Authenticator-App kompatibel.

## Entscheidung

1. **TOTP nach RFC 6238 (SHA-1, 6 Stellen, 30 Sekunden):**
   - Pro Eltern-Konto kann in den Einstellungen ein TOTP-Geheimnis erzeugt und nach Bestätigung eines gültigen Codes aktiviert werden.
   - Die Verifikation erlaubt ±1 Zeitschritt Toleranz.
   - Das Geheimnis und die Wiederherstellungscodes werden nur lokal in SQLite gespeichert; Wiederherstellungscodes ausschließlich als SHA-256-Hash.

2. **Anmeldung mit 2FA:**
   - Nach korrektem Passwort wird noch keine Session angelegt, sondern eine kurzlebige, serverseitig gespeicherte Challenge (5 Minuten) erzeugt und als `HttpOnly`-/`SameSite=Lax`-/`Secure`-Cookie (`/login`-Pfad) gesetzt.
   - Erst ein gültiger TOTP-Code oder ein unbenutzter Wiederherstellungscode erzeugt die eigentliche Web-Session.
   - Fehlversuche laufen über den vorhandenen Login-Rate-Limiter; Wiederherstellungscodes sind einmalig verwendbar.

3. **Verwaltung in den Einstellungen:**
   - `POST /settings/2fa/setup` erzeugt ein vorläufiges Geheimnis; in den Einstellungen werden QR-Code (serverseitig per `github.com/skip2/go-qrcode` als PNG erzeugt), Base32-Schlüssel und `otpauth://`-URL angezeigt.
   - `POST /settings/2fa/enable` bestätigt es mit einem TOTP-Code und zeigt einmalig acht Wiederherstellungscodes an.
   - `POST /settings/2fa/disable` verlangt das aktuelle Passwort und einen gültigen TOTP- oder Wiederherstellungscode.

4. **Datenmodell:**
   - Neue Tabellen `admin_totp`, `admin_recovery_codes` und `web_2fa_challenges` mit `ON DELETE CASCADE` auf `admins`.
   - Bestehende Datenbanken werden durch `CREATE TABLE IF NOT EXISTS` automatisch erweitert; keine Änderung bestehender Spalten nötig.

## Betrachtete Alternativen

1. **Passkeys/WebAuthn:**
   - *Vorteil:* phishing-resistent, komfortabel.
   - *Nachteil:* zusätzliche Abhängigkeit, Browser-/Origin-Konfiguration und aufwendigere Tests; kann später als weiterer Faktor ergänzt werden.
2. **E-Mail-/Benachrichtigungscode:**
   - *Nachteil:* Abhängigkeit von Mailversand und weniger sicher als TOTP.

## Konsequenzen

- **Positiv:**
  - Deutlich höherer Schutz der Eltern-Konten; TOTP selbst nutzt nur die Go-Standardbibliothek, für die QR-Code-Darstellung kommt lediglich `github.com/skip2/go-qrcode` hinzu.
  - Wiederherstellungscodes verhindern Aussperrung bei Verlust des Authenticator-Geräts (sofern die Codes sicher aufbewahrt wurden).
  - Bestehende Login-/CSRF-/Rate-Limit-Mechanismen werden wiederverwendet.
- **Negativ:**
  - Kein Passkey-/WebAuthn-Support; TOTP ist nicht phishing-resistent.
  - Das TOTP-Geheimnis liegt unverschlüsselt in der lokalen SQLite-DB (Dateirechte `0600`, wie die übrigen Daten); Schutz hängt von der Systemsicherheit des NAS ab.
  - Bei Verlust von Authenticator und Wiederherstellungscodes bleibt nur der direkte DB-Eingriff durch jemanden mit NAS-Zugriff.

## Ausblick: Passkeys / WebAuthn

Passkeys sind bewusst nicht Teil dieser Entscheidung. Eine spätere Ergänzung benötigt:

- WebAuthn-Bibliothek (z. B. `github.com/go-webauthn/webauthn`) und exakte RP-ID-/Origin-Konfiguration (`screentime.home.sindz.de` / `https://screentime.home.sindz.de`) sowie HTTPS.
- Tabellen für Credentials (Credential-ID, Public Key, Sign-Counter, Transports, AAGUID, Name, Zeitstempel) und kurzlebige Registration-/Login-Challenges.
- Browser-JavaScript für `navigator.credentials.create()` und `navigator.credentials.get()` in der Web-UI sowie CSRF-/Rate-Limit-Schutz für die Begin-/Finish-Endpunkte.
- Tests mit gemockten WebAuthn-Antworten bzw. virtuellem Authenticator; Passwort-/TOTP-Fallback muss erhalten bleiben, um Aussperrung zu vermeiden.

Siehe auch [SECURITY.md](../../SECURITY.md) für Betriebs- und Sicherheitshinweise.
