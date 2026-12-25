# Architecture Decision Records (ADRs)

Dieses Verzeichnis dokumentiert die wesentlichen Architekturentscheidungen für **screentime**.

| Nr. | Titel | Status | Datum |
| --- | --- | --- | --- |
| [0001](0001-architektur-und-technologiewahl.md) | Gesamtarchitektur, Scope und Technologiewahl (Go & SQLite) | Akzeptiert | 2026-12-20 |
| [0002](0002-protokoll-und-offline-durchsetzung.md) | Kommunikationsprotokoll (HTTPS + JSON + SSE) und Offline-first-Durchsetzung | Akzeptiert | 2026-12-20 |
| [0003](0003-client-rechtekonzept-und-sudo-schutz.md) | Rechtekonzept auf Kinderrechnern (Non-Root-Agent, Polkit, PAM & Sudo-Schutz) | Akzeptiert | 2026-12-20 |
| [0004](0004-session-erfassung-und-sperrverhalten.md) | Sitzungserfassung und Sperrverhalten über `systemd-logind` | Akzeptiert | 2026-12-20 |
| [0005](0005-sicherheit-authentifizierung-und-betrieb-nas.md) | Sicherheit, Authentifizierung und Rootless-Podman-Betrieb hinter Traefik | Akzeptiert | 2026-12-20 |
| [0006](0006-webui-und-pwa-fuer-android.md) | Web-Oberfläche als PWA für Desktop und Android | Akzeptiert | 2026-12-20 |
| [0007](0007-home-assistant-integration.md) | Home-Assistant-Integration über Admin-REST-API (API-Tokens) | Akzeptiert | 2026-12-20 |
| [0008](0008-eltern-konten-verwaltung.md) | Mehrere Eltern-Konten mit gemeinsamen Rechten | Akzeptiert | 2026-12-25 |
| [0009](0009-totp-2fa.md) | Zwei-Faktor-Authentifizierung per TOTP | Akzeptiert | 2026-12-25 |
| [0010](0010-einladungen-und-passwort-reset.md) | E-Mail-Einladungen und Passwort-Reset für Eltern-Konten | Akzeptiert | 2026-12-25 |
