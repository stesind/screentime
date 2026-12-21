# screentime

Schlanke, selbstgehostete Bildschirmzeit-Steuerung für Linux-Kinderrechner (**Arch Linux**, **CachyOS**, **Ubuntu**) mit zentralem NAS-Server (**Podman Rootless** hinter **Traefik**) und **Mobile-First-PWA** für Android und Desktop.

## Funktionsumfang

* **Kind-Profile** mit Tageslimits & erlaubten Zeitfenstern pro Wochentag (rechnerübergreifende Zeitzählung bei mehreren PCs)
* **Sofort-Aktionen per Handy/PWA:** `+15 Min`, `+30 Min`, `-15 Min`, `Sofort sperren` und `Entsperren` mit Echtzeit-Push über Server-Sent Events (SSE)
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
4. Im Browser `https://screentime.example.com` öffnen → einmalig das Eltern-Konto anlegen (`/setup`).
5. Auf Android im Browser öffnen und **„App installieren“ / „Zum Startbildschirm hinzufügen“** wählen.
6. Kind-Profil anlegen und unter **Rechner** einen Client-Token erzeugen.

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

Für Updates oder weitere Benutzer auf einem bereits eingerichteten Rechner (behält den bestehenden `/etc/screentime/token`):

```bash
./deploy/client/deploy-remote.sh admin@kids-pc.local --users lisa,max --keep-token
```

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

Über dedizierte API-Tokens (erstellbar unter **Einstellungen → API-Tokens**) bietet der Server eine Home-Assistant-kompatible JSON-REST-API (`/api/v1/admin/profiles`, `/bonus`, `/lock`, `/unlock`):

1. In der Web-UI unter **Einstellungen** einen API-Token (z. B. `Home Assistant`) erstellen.
2. In Home Assistants `secrets.yaml` hinterlegen:
   ```yaml
   screentime_auth_header: "Bearer <DEIN-API-TOKEN>"
   ```
3. Vorlage [deploy/homeassistant/screentime.yaml](deploy/homeassistant/screentime.yaml) in Home Assistant übernehmen und die Profil-ID anpassen.
   * Enthält Sensoren für Restzeit, Verbrauch, Status, Aktiv- und Sperrzustand.
   * Enthält `rest_command`-Aktionen für `+15m`, `Sperren`, `Entsperren` sowie ein idempotentes `set_min`-Beispiel, um z. B. Android-Zeiten aus einer Home-Assistant-Family-Link-Integration automatisch auf das Linux-Tagesbudget anzurechnen.

## Lizenz, Datenschutz & Haftungsausschluss

* **Lizenz / License:** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)
* **Datenschutzerklärung / Privacy Notice:** [Deutsch (PRIVACY.md)](PRIVACY.md) · [English (PRIVACY.en.md)](PRIVACY.en.md)
* **Haftungsausschluss / Disclaimer:** [Deutsch (DISCLAIMER.md)](DISCLAIMER.md) · [English (DISCLAIMER.en.md)](DISCLAIMER.en.md)

Diese Hinweise sowie der Sprachumschalter (`DE / EN`, inkl. automatischer `Accept-Language`-Erkennung) sind auch direkt in der Web-Oberfläche unter `/legal` verfügbar.
