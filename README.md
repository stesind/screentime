# screentime

Schlanke, selbstgehostete Bildschirmzeit-Steuerung für Linux-Kinderrechner (**Arch Linux**, **CachyOS**, **Ubuntu**) mit zentralem NAS-Server (**Podman Rootless** hinter **Traefik**) und **Mobile-First-PWA** für Android und Desktop.

## Funktionsumfang

* **Kind-Profile** mit Tageslimits & erlaubten Zeitfenstern pro Wochentag (rechnerübergreifende Zeitzählung bei mehreren PCs)
* **Mehrere Eltern-Konten** mit gemeinsamen Rechten (anlegen/löschen unter **Einstellungen → Eltern-Konten**, letztes Konto geschützt)
* **E-Mail-Einladungen & Passwort-Reset:** Neue Eltern-Konten können optional per E-Mail eingeladen werden und ihr Passwort selbst setzen; mit hinterlegter E-Mail-Adresse steht ein sicherer Passwort-Reset per E-Mail zur Verfügung (SMTP-Konfiguration per Umgebungsvariablen)
* **Zwei-Faktor-Authentifizierung (TOTP)** pro Eltern-Konto mit Authenticator-App und einmaligen Wiederherstellungscodes (unter **Einstellungen → Zwei-Faktor-Authentifizierung**)
* **7-Tage-Verbrauchsdiagramm (Family-Link-Stil):** Gestapelte Säulen pro Kind mit farbigen Schichten pro Rechner, Y-Achsen-Skala, Limit-Linie, Farblegende und antippbaren Tagesdetails
* **Sofort-Aktionen per Handy/PWA:** `+15 Min`, `+30 Min`, `-15 Min`, `Sofort sperren` und `Entsperren` mit Echtzeit-Push über Server-Sent Events (SSE), inkl. DE/EN-Mehrsprachigkeit und Auto/Hell/Dunkel-Theme
* **100 % Offline-first:** Lokale Zeitzählung & Sperre laufen auf dem Kinderrechner lückenlos weiter, auch ohne WLAN oder bei Offline-Boot
* **Kein `root`-Netzwerkdienst:** Der Client-Agent läuft als unprivilegierter Benutzer `_screentime` mit schmaler Polkit-Regel (`loginctl`) und Fail-Open-PAM-Check
* **Dreifacher Sudo-/Admin-Schutz:** Sperrt niemals `UID < 1000`, niemals Mitglieder von `sudo`/`wheel`/`admin` und nur Benutzer aus der lokalen Opt-in-Liste `managed_users`

## Architektur-Entscheidungen (ADRs)

Alle wesentlichen Entscheidungen sind in [docs/adr/README.md](docs/adr/README.md) dokumentiert.

## Projektstruktur

```text
cmd/
  screentime-server/   # NAS-Server (HTTP + eingebettete PWA + SQLite)
  screentime-agent/    # Linux-Client-Daemon (Arch, CachyOS, Ubuntu)
internal/
  protocol/            # Gemeinsame JSON-Typen (Policy, Heartbeat, SSE)
  policy/              # Reine Evaluierungslogik (Zeitfenster, Limit, Bonus)
  server/              # HTTP-Handler, Argon2id-Auth, CSRF, SQLite, SSE, PWA
  agent/               # loginctl-Integration, Offline-Cache, Sudo-Schutz, Sync
deploy/
  nas/                 # Containerfile, Podman Quadlet (.container), .env & Traefik-Config
  client/              # systemd-Unit, Polkit-Regel, PAM-Skript, Notifier, SSH-Installer
  homeassistant/       # Home Assistant YAML-Package (REST-Sensoren, Commands & Family-Link-Beispiel)
docs/adr/              # Architecture Decision Records
```

## Bauen & Testen

Das `Makefile` nutzt automatisch ein lokales `go` oder fällt nahtlos auf `podman` (`golang:1.26-alpine`) zurück:

```bash
make test            # Unit- & Integrationstests ausführen
make build           # Statische Binaries bin/screentime-server & bin/screentime-agent bauen
make image           # Rootless-Container-Image für das NAS bauen
make install-quadlet # Image bauen, ~/containers/screentime & Quadlet installieren
```

## Betrieb auf dem NAS (Podman Rootless Quadlet + Traefik)

Konfiguration und Daten liegen unter `~/containers/screentime/`, die Quadlet-Unit unter `~/.config/containers/systemd/screentime.container`:

1. Image bauen und Quadlet, Verzeichnisse & Traefik-Route einrichten:
   ```bash
   make install-quadlet
   ```
   *(Legt `~/containers/screentime/.env` mit `chmod 600`, `~/containers/screentime/data/`, `~/.config/containers/systemd/screentime.container` und `~/containers/traefik/dynamic/screentime.yaml` mit `tls: {}` an und führt `systemctl --user daemon-reload` aus.)*
2. Bei Bedarf `~/containers/screentime/.env` oder `~/containers/traefik/dynamic/screentime.yaml` anpassen.
3. Dienst starten und Logs prüfen:
   ```bash
   systemctl --user start screentime.service
   journalctl --user -u screentime.service -f
   ```
4. Im Browser `https://screentime.example.com` öffnen → einmalig das erste Eltern-Konto anlegen (`/setup`).
5. Auf Android im Browser öffnen und **„App installieren“ / „Zum Startbildschirm hinzufügen“** wählen.
6. Im `☰`-Menü über **+ Kind anlegen** ein Kind-Profil erstellen, unter **Rechner** den Kinder-PC anlegen (Token kopieren) und dort den **Linux-Benutzernamen dem Kind-Profil zuordnen**.

### Eltern-Konten verwalten

* Die Ersteinrichtung über `/setup` legt das erste Eltern-Konto an.
* Unter **Einstellungen → Eltern-Konten** können weitere Eltern-Konten mit eigenem Benutzernamen und Passwort angelegt sowie andere Konten gelöscht werden. Alternativ kannst du ein Konto **per E-Mail einladen** (siehe unten); die eingeladene Person setzt ihr Passwort selbst über einen Einladungslink.
* Schutzregeln: Das aktuell angemeldete Konto kann nicht gelöscht werden, das letzte verbleibende Eltern-Konto ebenfalls nicht. Beim Löschen eines Kontos werden dessen aktive Sitzungen sofort abgemeldet.
* Das eigene Passwort änderst du unter **Einstellungen → Passwort ändern**; dabei werden die übrigen Sitzungen deines Kontos abgemeldet.
* Unter **Einstellungen → E-Mail-Adresse** hinterlegst du eine E-Mail-Adresse für dein Konto (Änderungen erfordern das aktuelle Passwort). Sie wird für den Passwort-Reset benötigt.

### Zwei-Faktor-Authentifizierung (TOTP)

* Unter **Einstellungen → Zwei-Faktor-Authentifizierung (TOTP)** kannst du für dein Eltern-Konto eine Authenticator-App (z. B. Aegis, FreeOTP, Google Authenticator) einrichten.
* Nach **2FA einrichten** werden ein QR-Code, ein Base32-Schlüssel und eine `otpauth://`-URL angezeigt; mit einem 6-stelligen Code bestätigst du die Aktivierung.
* Bei der Aktivierung werden **acht Wiederherstellungscodes** einmalig angezeigt. Jeder Code kann einmal für die Anmeldung verwendet werden, falls du keinen Zugriff auf dein Authenticator-Gerät hast.
* Beim Login fragt ScreenTime nach Passwort und gültigem TOTP-Code bzw. Wiederherstellungscode. Zum Deaktivieren sind aktuelles Passwort und ein gültiger Code nötig.

### E-Mail-Einladungen & Passwort-Reset

Der E-Mail-Versand ist **optional** und wird über Umgebungsvariablen konfiguriert (in `~/containers/screentime/.env`). Ohne `SCREENTIME_SMTP_HOST` bleiben E-Mail-Einladungen und der Passwort-Reset deaktiviert; die manuelle Kontoanlage in den Einstellungen funktioniert weiterhin.

* **Einladung:** Unter **Einstellungen → Eltern-Konten → Per E-Mail einladen** gibst du Benutzername und E-Mail-Adresse ein. ScreenTime legt ein wartendes Konto an und sendet einen Einladungslink (7 Tage gültig). Die eingeladene Person wählt über den Link ihr eigenes Passwort; vorher ist keine Anmeldung möglich.
* **Passwort-Reset:** Über **Passwort vergessen?** auf der Anmeldeseite kann eine E-Mail-Adresse angegeben werden. Existiert ein Konto mit dieser Adresse, wird ein Reset-Link (1 Stunde gültig) an die hinterlegte Adresse gesendet. Die Antwort ist bewusst immer gleich, um keine Konten zu verraten.
* **Sicherheit:** Einladungs- und Reset-Tokens werden nur als SHA-256-Hash in der SQLite-Datenbank gespeichert, sind einmalig verwendbar und laufen ab. Ein Passwort-Reset meldet alle bestehenden Sitzungen ab und lässt eine aktive TOTP-2FA unangetastet. Fehlversuche/Anfragen für den Reset-Versand werden pro IP begrenzt. Der E-Mail-Link verwendet ausschließlich `SCREENTIME_PUBLIC_URL`, nie den `Host`-Header der Anfrage.
* **Deaktivieren:** Variablen auskommentieren/entfernen und `systemctl --user restart screentime.service` ausführen.

| Umgebungsvariable | Pflicht bei E-Mail | Beschreibung |
| --- | --- | --- |
| `SCREENTIME_PUBLIC_URL` | ja | Extern erreichbare Basis-URL ohne Pfad, z. B. `https://screentime.example.com` (muss zum Aufruf im Browser passen). |
| `SCREENTIME_SMTP_HOST` | ja | SMTP-Server-Hostname. Ist sie leer, ist der E-Mail-Versand deaktiviert. |
| `SCREENTIME_SMTP_PORT` | nein | SMTP-Port (Standard: `587`; für implizites TLS z. B. `465`). |
| `SCREENTIME_SMTP_USER` | nein | SMTP-Benutzername für AUTH PLAIN (bei Mailjet/den meisten Anbietern erforderlich). |
| `SCREENTIME_SMTP_PASSWORD` | nein | SMTP-Passwort bzw. API-Key; nur in der `chmod 600` geschützten `.env` speichern. |
| `SCREENTIME_SMTP_FROM` | ja | Absender, z. B. `ScreenTime <screentime@example.com>`; Anzeigename optional. |
| `SCREENTIME_SMTP_TLS` | nein | `starttls` (Standard), `tls` (implizites TLS) oder `none` (nur für lokale Relays). |

Beispiel für `~/containers/screentime/.env` (Werte anpassen, keine echten Zugangsdaten einchecken):

```dotenv
SCREENTIME_PUBLIC_URL=https://screentime.example.com
SCREENTIME_SMTP_HOST=smtp.example.com
SCREENTIME_SMTP_PORT=587
SCREENTIME_SMTP_USER=screentime
SCREENTIME_SMTP_PASSWORD=sehr-geheimes-passwort
SCREENTIME_SMTP_FROM=screentime@example.com
SCREENTIME_SMTP_TLS=starttls
```

### Wichtig: Benutzerzuordnung & Client-Token-Rotation

* **Zweiseitige Benutzerzuordnung (Pflicht):** Damit die Bildschirmzeit für ein Kind aktiv gezählt und durchgesetzt wird, muss der exakte Linux-Benutzername an **zwei Stellen** hinterlegt sein:
  1. **Im Web-UI unter „Rechner“:** Beim jeweiligen PC den Linux-Benutzernamen (z. B. `lisa`) dem passenden Kind-Profil zuordnen. Nutzt ein Kind mehrere PCs (auch mit unterschiedlichen Linux-Benutzernamen), werden die Zeiten automatisch rechnerübergreifend summiert.
  2. **Auf dem Kinderrechner (`/etc/screentime/agent.toml`):** Derselbe Benutzername muss lokal in `managed_users = ["lisa"]` stehen (Opt-in-Schutz: Konten außerhalb dieser Liste sowie `UID < 1000` und `sudo`/`wheel`/`admin` werden niemals gesperrt).
* **Wann muss ein Client-Token rotiert werden?**
  Der Client-Token wird beim Anlegen nur **einmalig** angezeigt (auf dem Server liegt nur sein SHA-256-Hash). Eine Rotation über **Rechner → Token rotieren** ist erforderlich, wenn:
  * der Verdacht besteht, dass der Token bekannt wurde oder ein Rechner verloren/weitergegeben wurde, oder
  * ein bereits angelegter Rechner neu aufgesetzt wird und der ursprüngliche Token nicht mehr vorliegt.
  * **Nicht nötig** ist eine Rotation beim Hinzufügen weiterer Benutzer auf demselben PC oder bei Agent-Updates – dafür einfach `--keep-token` in `deploy-remote.sh` nutzen.
  * Nach einer Rotation ist der alte Token sofort ungültig; der neue Token muss in `/etc/screentime/token` hinterlegt und `screentime-agent.service` neu gestartet werden.

## Einrichtung auf Kinderrechnern (Arch / CachyOS / Ubuntu)

### Option A: Remote-Installation per SSH (empfohlen)

Vom NAS (oder deinem Entwicklungsrechner) direkt auf den Kinderrechner ausrollen – baut bei Bedarf automatisch das passende statische Binary (`amd64` / `arm64`), fragt den Client-Token verdeckt ab und startet den Dienst:

```bash
./deploy/client/deploy-remote.sh admin@kids-pc.local --users lisa
```

Mit automatischer Aktivierung des Fail-Open-PAM-Login-Blockers (inkl. `.bak`-Backup):

```bash
./deploy/client/deploy-remote.sh admin@kids-pc.local --users lisa --enable-pam
```

Für Updates oder weitere Benutzer auf einem bereits eingerichteten Rechner (behält den bestehenden `/etc/screentime/token`; alle verwalteten Benutzer des PCs gemeinsam angeben):

```bash
./deploy/client/deploy-remote.sh admin@kids-pc.local --users lisa,max --keep-token
```

#### Optionen von `deploy/client/deploy-remote.sh`

| Option | Beschreibung |
| --- | --- |
| `<user@host>` | SSH-Ziel des Kinderrechners (erforderlich, benötigt `sudo`-Rechte auf dem Zielrechner) |
| `--users <u1,u2>` | Kommagetrennte Linux-Benutzernamen für `managed_users` (überschreibt `agent.toml`; bei mehreren Kindern alle gemeinsam angeben; wird sonst interaktiv abgefragt) |
| `--server-url <url>` | URL des ScreenTime-Servers (Standard: `https://screentime.example.com`) |
| `--token <token>` | Client-Token aus der Web-UI (besser `--token-file` oder die verdeckte Eingabeaufforderung nutzen) |
| `--token-file <pfad>` | Lokale Datei, aus der der Client-Token gelesen wird |
| `--keep-token` | Behält den vorhandenen `/etc/screentime/token` auf dem Zielrechner (ideal für Updates oder weitere Benutzer; bricht ab, falls dort noch kein Token existiert) |
| `--enable-pam` | Aktiviert den Fail-Open PAM-Login-Blocker in `/etc/pam.d/system-login` (Arch/CachyOS) bzw. `/etc/pam.d/common-account` (Ubuntu) inkl. `.bak`-Backup (idempotent) |
| `--count-tty` | Zählt zusätzlich Textkonsolen (TTY) als Bildschirmzeit (Standard: `false`) |
| `--binary <pfad>` | Verwendet ein bestimmtes `screentime-agent`-Binary statt des Standard-Pfads |
| `--skip-build` | Deaktiviert den automatischen Build, falls das passende Binary lokal fehlt |
| `-p`, `--port <port>` | Abweichender SSH-Port (Standard: `22`) |
| `-h`, `--help` | Zeigt die Hilfe an |

### Option B: Lokale Installation auf dem Kinderrechner

1. Das gebaute statische Binary `bin/screentime-agent` und den Ordner `deploy/client/` auf den Kinderrechner kopieren.
2. Installer als `root` ausführen:
   ```bash
   sudo ./deploy/client/install-client.sh ./bin/screentime-agent
   ```
3. `/etc/screentime/agent.toml` anpassen (`server_url` und `managed_users = ["lisa"]`) und den Client-Token aus der Web-UI in `/etc/screentime/token` (`chmod 600`, Eigentümer `_screentime`) eintragen.
4. Dienst aktivieren:
   ```bash
   sudo systemctl enable --now screentime-agent.service
   ```
5. Optional (empfohlen) PAM-Login-Blocker (Fail-Open) eintragen:
   * **Arch / CachyOS** (`/etc/pam.d/system-login`):
     ```text
     account required pam_exec.so quiet /usr/local/libexec/screentime-pam-check
     ```
   * **Ubuntu** (`/etc/pam.d/common-account`):
     ```text
     account required pam_exec.so quiet /usr/local/libexec/screentime-pam-check
     ```

## Home-Assistant-Integration (inkl. optionaler Family-Link-Kopplung)

Über dedizierte API-Tokens (erstellbar unter **Einstellungen → API-Tokens**) bietet der Server eine Home-Assistant-kompatible JSON-REST-API (`/api/v1/admin/profiles`, `/bonus`, `/lock`, `/unlock`).

### Einrichtung Schritt für Schritt

1. **API-Token erstellen:** In der ScreenTime-Web-UI unter **Einstellungen → API-Tokens** einen Token (z. B. `Home Assistant`) anlegen und kopieren.
2. **Secret in Home Assistant hinterlegen:** In der `secrets.yaml` von Home Assistant eintragen:
   ```yaml
   screentime_auth_header: "Bearer <DEIN-API-TOKEN>"
   ```
3. **Packages aktivieren:** In der `configuration.yaml` von Home Assistant (falls noch nicht vorhanden) ergänzen:
   ```yaml
   homeassistant:
     packages: !include_dir_named packages
   ```
4. **Package einbinden:** Die Vorlage [deploy/homeassistant/screentime.yaml](deploy/homeassistant/screentime.yaml) nach `config/packages/screentime.yaml` kopieren und anpassen:
   * Profil-ID (`lisa`) für jedes gewünschte Kind-Profil duplizieren/anpassen.
   * Server-URL anpassen: `https://screentime.example.com` – oder direkt `http://screentime:8080`, falls Home Assistant und ScreenTime im selben Podman-/Docker-Netzwerk (`proxy`) laufen.
5. **Home Assistant neu starten:** Danach stehen pro Kind Sensoren (`restzeit`, `verbraucht`, `7_tage` inkl. `history_7d`/`by_client`, `status`), Binary-Sensoren (`aktiv`, `gesperrt`), Skripte (`plus_15`, `lock`, `unlock`) sowie `rest_command`-Aktionen (inkl. idempotentem `set_min` für eine optionale Family-Link-Kopplung) bereit.

### Beispiel-Dashboard-Karte (100 % nativ ohne HACS)

In Home Assistant über **Dashboard bearbeiten → Karte hinzufügen → Manuell** einfügen (für weitere Kinder einfach `lisa` ersetzen; ein Beispiel für ein gestapeltes 7-Tage-Säulendiagramm mit HACS `apexcharts-card` steht ebenfalls in [deploy/homeassistant/screentime.yaml](deploy/homeassistant/screentime.yaml)):

```yaml
type: vertical-stack
cards:
  - type: entities
    title: Bildschirmzeit · Lisa
    entities:
      - entity: sensor.screentime_lisa_restzeit
        name: Restzeit heute
      - entity: sensor.screentime_lisa_verbraucht
        name: Verbraucht heute
      - entity: binary_sensor.screentime_lisa_aktiv
        name: Aktiv am PC
      - entity: binary_sensor.screentime_lisa_gesperrt
        name: Gesperrt
  - type: horizontal-stack
    cards:
      - type: button
        name: +15 Min
        icon: mdi:clock-plus-outline
        tap_action:
          action: perform-action
          perform_action: script.screentime_lisa_plus_15
      - type: button
        name: Sperren
        icon: mdi:lock
        tap_action:
          action: perform-action
          perform_action: script.screentime_lisa_lock
      - type: button
        name: Entsperren
        icon: mdi:lock-open-variant
        tap_action:
          action: perform-action
          perform_action: script.screentime_lisa_unlock
  - type: markdown
    content: |
      {% set s = 'sensor.screentime_lisa_7_tage' %}
      {% set hist = state_attr(s, 'history_7d') or [] %}
      **Letzte 7 Tage:** {{ states(s) }} Min · **Ø/Tag:** {{ state_attr(s, 'week_avg_min') or 0 }} Min

      | Tag | Gesamt | Rechner |
      | --- | ---: | --- |
      {% for d in hist -%}
      | {{ d.date }} ({{ d.weekday }}) | **{{ d.total_min }} Min** | {% if d.by_client %}{% for name, mins in d.by_client.items() %}{{ name }}: {{ mins }}m{% if not loop.last %}, {% endif %}{% endfor %}{% else %}–{% endif %} |
      {% endfor %}
```

## Sicherheit & sicherer Betrieb

Wichtige Hinweise für einen sicheren Betrieb (HTTPS/Traefik, `SCREENTIME_TRUST_PROXY`, starke Passwörter und 2FA, API-Tokens, Sessions, Datenbank-/Backup-Schutz, Netzwerkbeschränkung, Passkey-Ausblick) stehen ausführlich in [SECURITY.md](SECURITY.md).

Kurzfassung:

* Web-UI ausschließlich über HTTPS/Traefik betreiben; Port `8080` nicht direkt veröffentlichen.
* `SCREENTIME_TRUST_PROXY=true` nur hinter einem vertrauenswürdigen Reverse Proxy setzen.
* Individuelle starke Passwörter, TOTP-2FA und sichere Aufbewahrung der Wiederherstellungscodes.
* API-Tokens nur bei Bedarf anlegen, getrennt speichern und bei Verdacht widerrufen.
* SQLite-Datenbank und Backups schützen (keine Verschlüsselung at rest); Datenträgerverschlüsselung nutzen.
* Zugriff auf LAN/VPN beschränken und System, Container sowie Clients aktuell halten.

## Lizenz, Datenschutz & Haftungsausschluss

* **Lizenz / License:** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)
* **Sicherheit / Security:** [SECURITY.md](SECURITY.md)
* **Datenschutzerklärung / Privacy Notice:** [Deutsch (PRIVACY.md)](PRIVACY.md) · [English (PRIVACY.en.md)](PRIVACY.en.md)
* **Haftungsausschluss / Disclaimer:** [Deutsch (DISCLAIMER.md)](DISCLAIMER.md) · [English (DISCLAIMER.en.md)](DISCLAIMER.en.md)

Diese Hinweise sowie der Sprachumschalter (`DE / EN`, inkl. automatischer `Accept-Language`-Erkennung) sind auch direkt in der Web-Oberfläche unter `/legal` verfügbar.
