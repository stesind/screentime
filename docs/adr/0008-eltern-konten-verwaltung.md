# ADR 0008: Mehrere Eltern-Konten mit gemeinsamen Rechten

- **Status:** Akzeptiert
- **Datum:** 2026-12-25

## Kontext

Die Ersteinrichtung legt über `/setup` genau ein erstes Eltern-Konto an. In Familien gibt es aber häufig mehrere erziehungsberechtigte Personen, die Bildschirmzeiten verwalten sollen. Bisher gab es keine Möglichkeit, weitere Eltern-Konten über die Web-UI anzulegen; ein direkter Eingriff in die SQLite-Datenbank wäre fehleranfällig (Argon2id-Hash, Session-Bereinigung) und nicht dokumentiert.

## Entscheidung

1. **Mehrere Eltern-Konten in derselben `admins`-Tabelle:**
   - Alle Eltern-Konten sind gleichberechtigt (keine Rollen/Rechteunterschiede). Jedes Konto kann Profile, Rechner, API-Tokens und andere Eltern-Konten verwalten.
   - Benutzernamen bleiben eindeutig (`UNIQUE`); Passwörter werden weiterhin mit Argon2id und individuellem Salt gehasht.

2. **Verwaltung in den Einstellungen (`/settings`):**
   - `POST /settings/admins/new` legt ein weiteres Eltern-Konto an (Benutzername, Passwort mind. 8 Zeichen, Bestätigung).
   - `POST /settings/admins/{id}/delete` löscht ein anderes Eltern-Konto inklusive aller zugehörigen Web-Sessions.
   - Beide Endpunkte sind wie alle zustandsändernden Web-UI-Aktionen durch Session-Auth, CSRF-Token und Same-Origin-Prüfung geschützt.

3. **Schutzregeln:**
   - Das aktuell angemeldete Konto kann sich nicht selbst löschen.
   - Das letzte verbleibende Eltern-Konto kann nicht gelöscht werden (Schutz in der Store-Transaktion, zusätzlich in der UI nicht angeboten).
   - Beim Löschen eines Kontos werden dessen aktive Sitzungen sofort ungültig.
   - Die einmalige `/setup`-Seite bleibt weiterhin nur verfügbar, solange kein Admin existiert.

## Betrachtete Alternativen

1. **Nur ein Admin-Konto erlauben und Zugangsdaten teilen:**
   - *Nachteil:* Keine individuellen Passwörter/Sitzungen; eine Passwortänderung sperrt alle Familienmitglieder aus; keine gezielte Deaktivierung einzelner Konten.
2. **Rollenmodell (z. B. Admin vs. Nur-Lesen):**
   - *Nachteil:* Für den aktuellen Anwendungsfall (Eltern verwalten gemeinsam) unnötige Komplexität; alle Eltern benötigen dieselben Rechte. Kann später auf Basis der `admins`-Tabelle ergänzt werden.

## Konsequenzen

- **Positiv:**
  - Mehrere Eltern können jeweils mit eigenem Konto und eigenem Passwort arbeiten.
  - Sitzungen und Passwörter bleiben pro Person getrennt.
  - Sichere Schutzregeln verhindern versehentliches Aussperren.
- **Negativ:**
  - Es gibt noch keine granularen Rollen. Ein vergessenes Passwort eines anderen Eltern-Kontos ohne hinterlegte E-Mail-Adresse wird weiterhin durch Löschen und Neuanlegen ersetzt; mit hinterlegter E-Mail-Adresse stehen seit [ADR 0010](0010-einladungen-und-passwort-reset.md) E-Mail-Einladungen und Passwort-Reset zur Verfügung (das eigene Passwort kann weiterhin geändert werden).
  - Alle Eltern-Konten teilen sich dieselben API-Tokens und können diese einsehen/widerrufen.
