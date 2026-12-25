# ADR 0010: E-Mail-Einladungen und Passwort-Reset für Eltern-Konten

- **Status:** Akzeptiert
- **Datum:** 2026-12-25

## Kontext

Mit ADR 0008 wurden mehrere Eltern-Konten eingeführt, aber neue Konten mussten mit einem vom anlegenden Elternteil vorgegebenen Passwort erstellt werden. Das Teilen eines Initialpassworts ist unsicher und für die eingeladene Person unkomfortabel. Außerdem gab es für vergessene Passwörter anderer Konten nur den Umweg, das Konto zu löschen und neu anzulegen (das eigene Passwort konnte bereits in den Einstellungen geändert werden).

Ein E-Mail-Versand ist für eine reine Self-Hosting-Anwendung optional: Viele Instanzen laufen ohne SMTP-Zugang. Die Funktionen müssen daher ohne SMTP sicher deaktivierbar bleiben und dürfen keine Zugangsdaten im Repository oder in Logs benötigen.

## Entscheidung

1. **Optionale E-Mail-Adresse pro Eltern-Konto:**
   - Die Tabelle `admins` erhält eine Spalte `email` (Standard leer). Bestehende Datenbanken werden beim Start per `ALTER TABLE` ergänzt; ein partieller Unique-Index stellt eindeutige, nicht-leere Adressen sicher.
   - Adressen werden getrimmt, kleingeschrieben und mit `net/mail` validiert.
   - Die eigene Adresse kann unter **Einstellungen → E-Mail-Adresse** nur nach Eingabe des aktuellen Passworts gesetzt/geändert werden. Beim Löschen eines Kontos wird die Adresse mit entfernt.

2. **Einladungen per E-Mail:**
   - Unter **Einstellungen → Eltern-Konten** bleibt die manuelle Kontoanlage mit Passwort erhalten. Zusätzlich gibt es (bei konfiguriertem SMTP) **Per E-Mail einladen** mit Benutzername und E-Mail-Adresse.
   - Es wird ein wartendes Konto mit leerem Passwort-Hash angelegt (Anmeldung nicht möglich, Darstellung als „Einladung offen“ in der Kontenliste) und ein zufälliges 256-Bit-Token erzeugt. Gespeichert wird nur der SHA-256-Hash in `admin_invites`; der Klartext-Link wird per E-Mail versendet.
   - Der Link zeigt auf `/invite/{token}`, ist **7 Tage** gültig und einmalig verwendbar. Die eingeladene Person setzt dort ihr eigenes Passwort (Argon2id, mind. 8 Zeichen, Bestätigung).
   - Schlägt der E-Mail-Versand fehl, wird das wartende Konto wieder entfernt, damit ein erneuter Versuch möglich ist.

3. **Passwort-Reset per E-Mail:**
   - Auf der Anmeldeseite führt **Passwort vergessen?** zu `/forgot-password`. Die Anfrage akzeptiert eine E-Mail-Adresse.
   - Existiert ein Konto mit dieser Adresse, wird ein 256-Bit-Token erzeugt und nur als SHA-256-Hash in `admin_password_resets` gespeichert; ein neuer Request ersetzt den vorherigen Link. Der Link zeigt auf `/reset-password/{token}`, ist **1 Stunde** gültig und einmalig verwendbar.
   - Die Antwort auf `POST /forgot-password` ist für existierende und unbekannte Adressen identisch (generische Erfolgsmeldung), um keine Konten-Enumeration zu ermöglichen. Anfragen werden pro IP über einen eigenen In-Memory-Rate-Limiter begrenzt.
   - Ein erfolgreicher Reset setzt das neue Passwort, löscht alle Web-Sessions des Kontos und entfernt offene Einladungs-/Reset-Tokens. TOTP-2FA bleibt bestehen; ein anschließender Login verlangt weiterhin den zweiten Faktor.

4. **SMTP-Konfiguration über Umgebungsvariablen:**
   - Der Versand nutzt ausschließlich die Go-Standardbibliothek (`net/smtp`, `crypto/tls`, `net/mail`), keine zusätzliche Abhängigkeit.
   - Konfiguration über `SCREENTIME_SMTP_HOST`, `SCREENTIME_SMTP_PORT` (Standard 587), `SCREENTIME_SMTP_USER`, `SCREENTIME_SMTP_PASSWORD`, `SCREENTIME_SMTP_FROM`, `SCREENTIME_SMTP_TLS` (`starttls` Standard, `tls`/implizit, `none` nur für lokale Relays) sowie `SCREENTIME_PUBLIC_URL`.
   - `SCREENTIME_PUBLIC_URL` ist bei aktivem SMTP Pflicht; E-Mail-Links werden ausschließlich daraus gebildet, nie aus dem `Host`-Header (Schutz vor Host-Header-Injection). Ohne `SCREENTIME_SMTP_HOST` sind Einladung/Reset deaktiviert und die Formulare in der UI ausgeblendet.
   - Absender und Empfänger werden gegen Header-Injection validiert; Betreff wird UTF-8/Q-kodiert; Zugangsdaten und Tokens werden nicht geloggt. Im NAS-Betrieb stehen die Werte in der `chmod 600` geschützten `~/containers/screentime/.env` (EnvironmentFile der Quadlet-Unit).

5. **Datenmodell & Migration:**
   - Neue Tabellen `admin_invites` und `admin_password_resets` mit `ON DELETE CASCADE` auf `admins` und je `UNIQUE(admin_id)` (maximal ein aktiver Link pro Konto und Zweck).
   - Bestehende Datenbanken werden automatisch erweitert (`CREATE TABLE IF NOT EXISTS`, `ALTER TABLE admins ADD COLUMN email ...`, Unique-Index). Abgelaufene Tokens werden beim Login/Aufräumen entfernt.

## Betrachtete Alternativen

1. **Einladung als reiner Magic-Link ohne Konto bis zur Annahme:**
   - *Nachteil:* Benutzername/Adresse müssten separat reserviert und auf Kollisionen mit bestehenden Konten geprüft werden; die Kontenliste müsste offene Einladungen aus einer zweiten Quelle zusammenführen. Das wartende Konto ist einfacher und zeigt offene Einladungen direkt an.
2. **Selbstregistrierung per E-Mail:**
   - *Nachteil:* Unerwünscht für eine private Familien-Instanz; jedes neue Konto bräuchte Freigabe oder es entstünde offene Registrierung. Einladungen lassen die Kontrolle bei den bestehenden Eltern.
3. **Passwort-Reset per Benutzername statt E-Mail:**
   - *Nachteil:* Ohne hinterlegte Adresse kein Versand möglich; eine Eingabe von Benutzername oder E-Mail könnte zusätzlich Enumeration erleichtern. Die reine E-Mail-Eingabe mit generischer Antwort ist schlanker.
4. **SMTP-Bibliothek als externe Abhängigkeit:**
   - *Nachteil:* Für STARTTLS/implizites TLS und AUTH PLAIN reicht die Standardbibliothek; weniger Supply-Chain-Risiko.

## Konsequenzen

- **Positiv:**
  - Eingeladene Eltern setzen ihr Passwort selbst; Initialpasswörter müssen nicht geteilt werden.
  - Vergessene Passwörter können sicher per E-Mail zurückgesetzt werden, ohne das Konto zu löschen.
  - Tokens sind gehasht, ablaufen, einmalig und nicht enumerierbar; Reset meldet Sitzungen ab und umgeht 2FA nicht.
  - Ohne SMTP bleibt das Verhalten wie bisher; keine Pflicht-Abhängigkeit von einem Mailanbieter.
- **Negativ:**
  - Die SQLite-Datenbank enthält nun optionale E-Mail-Adressen; bei externem SMTP werden Empfängeradresse, Benutzername und Link an den konfigurierten Anbieter übertragen (in Datenschutzhinweisen dokumentiert).
  - E-Mail-Versand ist synchron im Request mit Timeout; bei sehr langsamen SMTP-Servern kann eine Anfrage entsprechend dauern. Fehlversand wird geloggt und bei Einladungen zurückgerollt.
  - Konten ohne hinterlegte E-Mail-Adresse können den Self-Service-Reset nicht nutzen und müssen weiterhin von einem anderen Elternteil gelöscht/neu angelegt werden.

Siehe auch [ADR 0008](0008-eltern-konten-verwaltung.md), [ADR 0009](0009-totp-2fa.md), [README.md](../../README.md) und [SECURITY.md](../../SECURITY.md).
