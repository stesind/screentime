# Haftungsausschluss (Disclaimer)

*Sprache: **Deutsch** · [English](DISCLAIMER.en.md)*

**Stand:** 2026-12-20

## 1. Gewährleistung und Haftung

Diese Software wird unter der [GNU AGPL-3.0](LICENSE) **„wie besehen“ („AS IS“)** ohne jegliche ausdrückliche oder stillschweigende Gewährleistung bereitgestellt – insbesondere ohne Gewähr für Fehlerfreiheit, ständige Verfügbarkeit, Sicherheit oder Eignung für einen bestimmten Zweck.

Jegliche Haftung der Autoren und Mitwirkenden für direkte oder indirekte Schäden, Datenverlust, Systemausfälle oder Folgeschäden, die aus der Nutzung, Fehlkonfiguration oder Nichtnutzbarkeit dieser Software entstehen, ist – soweit gesetzlich zulässig – ausgeschlossen.

## 2. Besonderheiten bei Linux-Systemeingriffen (PAM, Polkit, systemd)

Die Einrichtung auf Linux-Clients greift optional in sicherheits- und anmelderelevante Systemkomponenten (`systemd-logind`, Polkit, PAM) ein:

* **Eigenverantwortliche Einrichtung:** Prüfe Konfigurationsdateien (`/etc/screentime/agent.toml`, Polkit-Regeln und PAM-Einträge) vor der Aktivierung sorgfältig. Halte beim ersten Testen von PAM-Änderungen immer eine separate aktive Root-/Admin-Sitzung offen und erstelle Backups.
* **Sudo-/Admin-Schutz:** Obwohl Agent und PAM-Skript Konten mit `UID < 1000` sowie Mitglieder der Gruppen `sudo`, `wheel` und `admin` standardmäßig schützen und PAM im Fail-Open-Modus arbeitet, kann für abweichende Systemkonfigurationen keine Garantie gegen Aussperrungen übernommen werden.
* **Möglicher Verlust ungespeicherter Daten:** Nach Ablauf der eingestellten Karenzzeit beendet der Client-Agent offene grafische Sitzungen des verwalteten Benutzers über `loginctl terminate-session`. Ungespeicherte Dokumente oder Spielfortschritte können dabei verloren gehen.

## 3. Keine Garantie gegen Umgehung / kein Ersatz für Erziehung

`screentime` ist ein technisches Hilfsmittel zur Unterstützung familiärer Vereinbarungen und **kein Ersatz für elterliche Begleitung oder Aufsicht**. Eine technische Bildschirmzeit-Steuerung kann bei physischem Zugriff auf die Hardware (z. B. BIOS/UEFI, Live-USB-Boot, Verstellen der Systemuhr bei vorhandenem Zugriff) grundsätzlich umgangen werden.

## 4. Betrieb und rechtliche Verantwortung

Für den sicheren Betrieb des Servers (HTTPS/TLS, Zugriffsschutz, Backups, regelmäßige Updates) sowie für die Einhaltung geltender gesetzlicher Bestimmungen (z. B. Datenschutz- und Persönlichkeitsrechte der betroffenen Nutzer) ist ausschließlich der jeweilige Betreiber verantwortlich.
