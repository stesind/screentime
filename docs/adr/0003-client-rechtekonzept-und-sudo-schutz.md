# ADR 0003: Rechtekonzept auf Kinderrechnern (Non-Root-Agent, Polkit, PAM & Sudo-Schutz)

- **Status:** Akzeptiert
- **Datum:** 2026-12-20

## Kontext

Der Dienst auf den Kinderrechnern (Arch Linux, CachyOS, Ubuntu) muss zwei gegensätzliche Anforderungen erfüllen:
1. **Manipulationssicherheit:** Ein Kinderkonto ohne Administratorrechte darf den Dienst nicht beenden, seine Konfiguration/Zähler nicht verändern und abgelaufene Zeit nicht durch einfaches Neuanmelden umgehen.
2. **Minimale Privilegien & Aussperrschutz:** Der Netzwerk-Agent soll **nicht** mit vollen `root`-Rechten laufen, und Konten mit `sudo`-Berechtigung dürfen unter keinen Umständen gesperrt werden können.

## Entscheidung

### 1. Dedizierter Systembenutzer `_screentime` (kein `root` im Betrieb)
Für die einmalige Installation (systemd-Unit, Polkit-Regel, PAM-Eintrag) ist `root` erforderlich. Im **laufenden Betrieb** läuft `screentime-agent` jedoch als unprivilegierter Systembenutzer `_screentime` (`User=_screentime`, `Group=_screentime`) mit strengem systemd-Sandboxing:
- `ProtectSystem=strict`
- `ProtectHome=true`
- `NoNewPrivileges=true`
- `PrivateTmp=true`
- `ProtectKernelTunables=true`, `ProtectKernelModules=true`
- Schreibzugriff ausschließlich auf `StateDirectory=screentime` (`/var/lib/screentime`, Modus `0700`) und `RuntimeDirectory=screentime` (`/run/screentime`, Modus `0755` für Status-Dateien, Unterverzeichnis `blocked/` für PAM).

### 2. Gezielte Session-Rechte über Polkit
Zum Sperren, Entsperren und Beenden fremder Sitzungen erhält ausschließlich `_screentime` über `/etc/polkit-1/rules.d/50-screentime.rules` genau zwei `systemd-logind`-Aktionen:
- `org.freedesktop.login1.lock-sessions` (Sperren/Entsperren von Sitzungen)
- `org.freedesktop.login1.manage` (Beenden von Sitzungen nach Ablauf der Karenzzeit)

Polkit-JavaScript-Regeln (`.rules`) werden sowohl von Arch Linux / CachyOS als auch von Ubuntu (ab 24.04) einheitlich unterstützt.

### 3. Login-Abweisung per PAM (`pam_exec.so`, Fail-Open)
Damit ein gesperrtes Kind sich nicht immer wieder kurz anmelden kann, prüft ein minimales POSIX-Shell-Skript (`/usr/local/libexec/screentime-pam-check`, ~20 Zeilen, `0755`, Besitz `root:root`) im PAM-`account`-Stack:
- **Arch Linux / CachyOS:** `/etc/pam.d/system-login` (erfasst Display-Manager & TTY, greift bewusst *nicht* bei `sudo`/`su`).
- **Ubuntu:** `/etc/pam.d/common-account` (oder gezielt im jeweiligen Display-Manager wie `gdm-password`/`sddm`).

```text
account required pam_exec.so quiet /usr/local/libexec/screentime-pam-check
```

Das Skript prüft nur, ob `/run/screentime/blocked/<uid>` existiert und Eigentümer `_screentime` ist. Fehlt das Verzeichnis oder läuft der Agent nicht, liefert das Skript **immer `exit 0` (Fail-Open)**, damit ein Fehler niemals den Rechner unbenutzbar macht.

### 4. Desktop-Benachrichtigungen ohne UID-Wechsel
Statt dass der Agent als `root` in die grafische Session des Kindes eindringt, schreibt `_screentime` pro Benutzer eine kleine lesbare Statusdatei `/run/screentime/status/<uid>.json` (nur Restzeit, Sperrgrund, Bonuszeit-Event). Ein optionaler, unprivilegierter `systemd --user`-Dienst (oder `/etc/xdg/autostart/`) im Kinderkonto beobachtet diese Datei und zeigt Benachrichtigungen über `notify-send` an.

### 5. Dreifacher Schutz für Admin-/Sudo-Konten (Defense in Depth)
Admin-Konten werden auf **drei unabhängigen Ebenen** vor Sperrung geschützt:
1. **Lokale Opt-in-Liste (`/etc/screentime/agent.toml`):** Der Agent verarbeitet ausschließlich Benutzernamen, die explizit in `managed_users = [...]` auf dem jeweiligen Rechner freigegeben sind. Selbst ein kompromittierter NAS-Server kann keinen anderen Benutzer sperren.
2. **Harte Gruppen- und UID-Prüfung (in Agent *und* PAM-Skript):**
   - `UID < 1000` (inkl. `root` und Systemkonten) werden immer ignoriert (`exit 0`).
   - Mitglieder der Gruppen `sudo`, `wheel` oder `admin` (Abdeckung von Ubuntu **und** Arch/CachyOS) werden hart ignoriert und mit einer Warnung protokolliert.
3. **PAM Fail-Open:** Bei fehlender Datei, ungültigem Dateieigentümer oder Skriptfehler wird der Login immer zugelassen.

## Betrachtete Alternativen

1. **Agent vollständig als `root` betreiben:**
   - *Nachteil:* Deutlich größere Angriffsfläche für einen dauerhaft laufenden Netzwerkprozess.
2. **Sperre über `passwd --lock` / `usermod --expiredate`:**
   - *Nachteil:* Erfordert dauerhafte Schreibrechte auf `/etc/shadow` (`root`), ändert persistente Systemdateien und birgt das Risiko, Konten bei einem Crash dauerhaft gesperrt zu lassen. Eine flüchtige Datei unter `/run/screentime/blocked/<uid>` verschwindet beim Reboot automatisch und lässt `/etc/shadow` unberührt.

## Konsequenzen

- **Positiv:**
  - Kein `root`-Netzwerkdienst auf den Kinderrechnern.
  - Selbst bei Konfigurationsfehlern oder Server-Kompromittierung können Admin-Konten nicht ausgesperrt werden.
  - Flüchtiger Zustand in `/run` verhindert permanente Aussperrung nach Abstürzen.
- **Negativ:**
  - Einmaliges Setup erfordert das Anlegen von Systemuser, Polkit-Regel und PAM-Zeile als `root` (wird über ein transparentes Installationsskript und klare Doku gelöst).
  - Nach einem Reboot mit abgelaufener Zeit muss der Agent kurz gestartet sein (~1–2 Sekunden), bevor er `/run/screentime/blocked/<uid>` aus der gecachten Policy neu erstellt (`Before=display-manager.service` in der systemd-Unit stellt dies sicher).
