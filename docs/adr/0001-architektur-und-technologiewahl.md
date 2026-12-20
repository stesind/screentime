# ADR 0001: Gesamtarchitektur, Scope und Technologiewahl (Go & SQLite)

- **Status:** Akzeptiert
- **Datum:** 2026-12-20

## Kontext

Für mehrere Linux-Kinderrechner mit unterschiedlichen Distributionen (**Arch Linux**, **CachyOS**, **Ubuntu**) wird eine einfache, zuverlässige und sicher selbstgehostete Bildschirmzeit-Steuerung benötigt. Der zentrale Dienst soll auf einem bestehenden NAS als **Podman-Rootless-Container** hinter einem vorhandenen **Traefik**-Reverse-Proxy laufen und komfortabel vom **Android-Smartphone** sowie im Browser bedienbar sein.

Bestehende Lösungen erfüllen die Anforderungen nur teilweise:
- `timekpr-next` arbeitet rein lokal ohne moderne Web-/Mobil-Steuerung; Community-Web-UIs wie `timekpr-webui` werden nicht mehr weiterentwickelt.
- `ScreenGuard` bietet zwar viele Features, ist aber noch jung (`v0.10.x`), läuft als `root`-Netzwerkdienst mit nicht abschaltbarem Remote-Auto-Update (`curl | bash`) und hatte zuletzt offene Probleme bei der Offline-Durchsetzung.

## Entscheidung

### 1. Klar abgegrenzter Funktionsumfang (Scope)
Das System konzentriert sich bewusst ausschließlich auf **Bildschirmzeit-Steuerung**:
- **Im Scope:**
  - Kind-Profile (ein Kind kann mehrere Linux-Rechner nutzen; die Tageszeit wird rechnerübergreifend summiert)
  - Tageslimits pro Wochentag
  - Erlaubte Zeitfenster pro Wochentag
  - Ad-hoc-Bonuszeit (z. B. `+15m`, `+30m`, `-15m`) mit sofortigem Push
  - Sofortsperre und vorzeitiges Entsperren
- **Bewusst außerhalb des Scopes:**
  - **Kein App-Filter:** Prozess-/Flatpak-Tracking ist auf Linux ein wartungsintensives Katz-und-Maus-Spiel und wird nicht benötigt.
  - **Kein Web-/DNS-Filter:** Unter HTTPS ist ohnehin nur Domain-Filterung per DNS sinnvoll; diese gehört zentral in einen dedizierten DNS-Filter (z. B. AdGuard Home oder Pi-hole auf dem NAS) in Kombination mit Browser-System-Policies gegen DNS-over-HTTPS (DoH).
  - **Kein Remote-Update-Mechanismus:** Der Server darf keinen Code auf Kinderrechnern nachladen oder ausführen.

### 2. Technologiewahl: Go-Monorepo mit zwei statischen Binaries
Das Projekt wird als **ein einzelnes Go-Repository** umgesetzt, das zwei statisch gelinkte Binaries (`CGO_ENABLED=0`) erzeugt:
- `cmd/screentime-server`: Zentraler HTTP-Server, eingebettete Web-UI/PWA (`embed.FS`) und **SQLite**-Datenbank (`modernc.org/sqlite`, reines Go ohne CGO).
- `cmd/screentime-agent`: Schlanker Linux-Client-Dienst für Arch, CachyOS und Ubuntu.

```text
cmd/
  screentime-server/   # NAS-Server (HTTP + PWA + SQLite)
  screentime-agent/    # Linux-Client-Daemon
internal/
  protocol/            # Gemeinsame JSON-Typen (Policy, Heartbeat, Events)
  policy/              # Reine Evaluierungslogik (Zeitfenster, Tageslimit, Bonus)
  server/              # HTTP-Handler, Auth, SQLite-Store, SSE-Broker, Web-UI
  agent/               # loginctl-Integration, lokaler Cache, Sudo-Schutz, Sync
deploy/
  nas/                 # Containerfile, Podman Quadlet (screentime.container + .env)
  client/              # systemd-Unit, Polkit-Regel, PAM-Skript, Notifier
```

## Betrachtete Alternativen

1. **Python (FastAPI + Stdlib-Agent):**
   - *Vorteil:* Vertraute Sprache, schnelle Entwicklung.
   - *Nachteil:* Auf Rolling-Release-Systemen (Arch/CachyOS) und Ubuntu unterscheiden sich Python-Versionen; für den Server sind größere Container-Images und Paket-Management nötig. Ein einzelnes statisches Go-Binary ist auf drei verschiedenen Distributionen deutlich wartungsärmer.
2. **Rust:**
   - *Vorteil:* Ebenfalls statische Binaries und hohe Speichersicherheit.
   - *Nachteil:* Höhere Einstiegshürde und längere Build-Zeiten für ein bewusst kleines Projekt mit wenigen hundert Zeilen Kernlogik.
3. **PostgreSQL statt SQLite:**
   - *Nachteil:* Zusätzlicher Container auf dem NAS ohne realen Mehrwert bei einer Familieninstallation mit einer Handvoll Clients.

## Konsequenzen

- **Positiv:**
  - Identisches Client-Binary für Arch, CachyOS und Ubuntu ohne Laufzeitabhängigkeiten (kein `venv`, keine Python-Upgrades, keine fehlenden Shared Libraries).
  - Minimales Container-Image (~15–20 MB) und geringer RAM-Verbrauch (< 20 MB) auf dem NAS.
  - Geteilte Policy-Auswertungslogik (`internal/policy`) zwischen Server und Client – garantiert konsistente Berechnung und einfache Unit-Tests.
  - Triviales Backup (eine einzige SQLite-Datei).
- **Negativ:**
  - Änderungen erfordern einen kurzen Go-Build (lokal oder per Multi-Stage-`Containerfile`).
  - Kein fertiges Distributionspaket (`.deb`/AUR) zum Start; Bereitstellung erfolgt zunächst über das gebaute Binary + Setup-Skript.
