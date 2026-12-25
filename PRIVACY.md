# Datenschutzerklärung (Privacy Notice)

*Sprache: **Deutsch** · [English](PRIVACY.en.md)*

**Stand:** 2026-12-25

Diese Software (**screentime**) ist eine reine **Self-Hosting-Anwendung** für den Betrieb auf eigener Hardware (z. B. einem privaten Heim-NAS). Der Entwickler bzw. das Repository-Projekt betreibt **keinen zentralen Dienst**, erhält **keine Daten** aus deiner Installation und setzt **keine Telemetrie-, Analyse- oder Drittanbieter-Dienste** ein.

Verantwortlicher im Sinne der DSGVO (sofern anwendbar) ist ausschließlich die jeweilige Person, die `screentime` auf ihrem eigenen Server betreibt.

## 1. Welche Daten lokal verarbeitet und gespeichert werden

Alle Daten verbleiben ausschließlich in der lokalen SQLite-Datenbank auf deinem eigenen Server (`/data/screentime.db`) sowie als lokaler Offline-Cache auf den verbundenen Linux-Clients (`/var/lib/screentime/` und flüchtig unter `/run/screentime/`):

* **Eltern-/Admin-Konten:** Benutzername, optional E-Mail-Adresse, Argon2id-Passwort-Hash (bei offenen E-Mail-Einladungen bis zur Annahme leer), Zeitstempel der Erstellung sowie serverseitige Session-Token-Hashes (`screentime_session`-Cookie). Bei aktivierter 2FA zusätzlich das TOTP-Geheimnis (Klartext in der lokalen SQLite-DB, Dateirechte `0600`), SHA-256-Hashes der Wiederherstellungscodes sowie kurzlebige, gehashte 2FA-Challenges. Für E-Mail-Einladungen und Passwort-Reset werden nur kurzlebige SHA-256-Hashes der Tokens samt Ablaufzeit gespeichert; die Klartext-Links existieren nur in der versendeten E-Mail. Auf Wunsch können E-Mail-Adressen in den Einstellungen geändert oder entfernt werden.
* **Kind-Profile & Regeln:** Gewählter Profilname (Anzeigename), Tageslimits, erlaubte Zeitfenster, Karenzzeit, heutige Bonusminuten sowie optional ein Sperrzeitpunkt (`locked_until`).
* **Client-Rechner & Zuordnungen:** Rechnername, SHA-256-Hash des Client-Bearer-Tokens, letzter Kontaktzeitpunkt (`last_seen`) sowie Zuordnung von Linux-Benutzernamen zu Kind-Profilen.
* **Nutzungsdaten (aggregiert):** Kumulierte tägliche Bildschirmzeit in Sekunden pro Kind-Profil, Rechner und Datum sowie der aktuelle Aktiv-/Sperrstatus.
* **API-Tokens (optional, z. B. für Home Assistant):** Token-Name, SHA-256-Hash und letzter Zugriffszeitpunkt.

## 2. Welche Daten ausdrücklich NICHT erhoben werden

* Keine Screenshots, keine Tastatureingaben (Keylogging), keine Kamera- oder Mikrofondaten.
* Kein Browserverlauf, keine besuchten URLs, keine DNS-Abfragen.
* Keine Liste genutzter Programme, Spiele oder geöffneter Dateien.
* Keine Standortdaten.
* Keine Übermittlung an externe Server, Clouds oder CDNs – alle Schriftarten, Stylesheets, Icons und Skripte werden lokal vom eigenen Server ausgeliefert.
* **Ausnahme nur bei konfiguriertem E-Mail-Versand:** Betreibt die Instanz einen vom Betreiber konfigurierten SMTP-Server (z. B. einen Mailjet-/Provider-Zugang), werden beim Versand von Einladungs- oder Passwort-Reset-E-Mails ausschließlich Empfänger-E-Mail-Adresse, Benutzername und der Einladungs-/Reset-Link an diesen SMTP-Server übermittelt. Der Betreiber wählt den SMTP-Anbieter selbst und ist für dessen Datenschutz/AVV verantwortlich; ohne SMTP-Konfiguration findet keine solche Übermittlung statt.

## 3. Cookies & lokale Speicherung im Browser

Die Web-Oberfläche verwendet ausschließlich **technisch notwendige Cookies und lokalen Browserspeicher**: das Session-Cookie (`screentime_session` mit `HttpOnly`, `SameSite=Lax` und `Secure` bei HTTPS) zur Anmeldung der Eltern, optional das kurzlebige 2FA-Challenge-Cookie (`screentime_2fa`, Pfad `/login`, 5 Minuten gültig), optional `screentime_lang` für die gewählte Sprache (`de`/`en`) sowie optional `screentime_theme` im `localStorage` für das gewählte Farbschema (Auto/Hell/Dunkel). Bei Installation als PWA speichert der Browser-Service-Worker lediglich statische Oberflächendateien (CSS/JS/Icons) lokal im Cache. Es werden keine Tracking- oder Werbe-Cookies eingesetzt.

## 4. Protokolldateien (Logs)

Server und Client-Agent schreiben technische Betriebs- und Fehlerprotokolle in die lokale Systemausgabe (`stdout`/systemd-Journal). Diese können IP-Adressen (bei fehlgeschlagenen Login-Versuchen und Passwort-Reset-Anfragen für das In-Memory-Rate-Limiting), Benutzernamen aus `managed_users` sowie Zeitpunkte von Sperr- oder Synchronisationsereignissen enthalten. Passwörter, Klartext-Tokens, Einladungs-/Reset-Links und SMTP-Zugangsdaten werden nicht protokolliert.

## 5. Löschung und Speicherdauer

* Lokale Tageszähler-Dateien auf den Linux-Clients (`usage-YYYY-MM-DD.json`) werden nach 14 Tagen automatisch bereinigt.
* Einladungs- und Passwort-Reset-Tokens sind nach Ablauf ungültig und werden nach der Nutzung bzw. beim Aufräumen aus der Datenbank entfernt. E-Mail-Adressen können in den Einstellungen geändert/entfernt werden.
* Auf dem Server können Profile, Client-Rechner, Eltern-Konten (außer dem letzten verbleibenden) und API-Tokens jederzeit über die Web-Oberfläche gelöscht werden; eine vollständige Löschung aller Daten erfolgt durch Entfernen der SQLite-Datenbankdatei (`screentime.db`).

*(Hinweis: Diese Datenschutzerklärung beschreibt die tatsächliche technische Datenverarbeitung der Software für den privaten Self-Hosting-Betrieb und stellt keine individuelle Rechtsberatung dar.)*
