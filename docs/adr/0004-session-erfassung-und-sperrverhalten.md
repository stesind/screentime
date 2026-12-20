# ADR 0004: Sitzungserfassung und Sperrverhalten über `systemd-logind`

- **Status:** Akzeptiert
- **Datum:** 2026-12-20

## Kontext

Die Kinderrechner nutzen unterschiedliche Desktop-Umgebungen auf Arch Linux, CachyOS (typischerweise KDE Plasma oder Wayland-Compositors wie Hyprland) und Ubuntu (GNOME). Die Zeitmessung und das Sperren sollen ohne Desktop-spezifische Abhängigkeiten funktionieren und bekannte Fallstricke (z. B. Weiterzählen während gesperrtem Bildschirm oder fehlendes `LockedHint` bei manchen Wayland-Screenlockern) vermeiden.

## Entscheidung

### 1. Sitzungserfassung über `loginctl` (10-Sekunden-Tick)
Alle 10 Sekunden fragt der Agent `systemd-logind` über `loginctl` ab (`loginctl list-sessions --json=short` bzw. `loginctl show-session <id> -p Type -p State -p Active -p LockedHint -p IdleHint -p User`):
- Eine Sitzung eines verwalteten (Nicht-Sudo-)Benutzers zählt genau dann als **aktiv**, wenn alle Bedingungen erfüllt sind:
  1. `Type` ist grafisch (`wayland` oder `x11`) – TTY/SSH-Hintergrundjobs zählen nicht als Desktop-Bildschirmzeit (außer gewünscht konfigurierbar).
  2. `State == active` und `Active == yes` (bei Benutzerwechsel zählt nur der aktuell aktive Benutzer am Bildschirm).
  3. `LockedHint == no` und `IdleHint == no`.
  4. Der Benutzer ist **nicht bereits durch den Agent gesperrt** (verhindert Weiterzählen bei Screenlockern wie `hyprlock`/`swaylock`, die `LockedHint` teils nicht an `logind` melden).
- Bei aktivem Benutzer wird die vergangene Zeit seit dem letzten Tick (gedeckelt auf `2 × Tick-Intervall`, damit Suspend/Standby niemals als Nutzungszeit nachgezählt wird) auf den lokalen Tageszähler addiert.

### 2. Zwei-Stufen-Sperre mit Warnungen und Karenzzeit
1. **Vorwarnungen:** Bei Erreichen von 15, 5 und 1 Minute Restzeit (sowohl Tageslimit als auch Ende eines Zeitfensters) aktualisiert der Agent `/run/screentime/status/<uid>.json`, sodass der unprivilegierte User-Notifier Desktop-Warnungen auslöst.
2. **Sofortige Sperre bei Ablauf (oder Sofortsperre durch Eltern):**
   - Agent legt `/run/screentime/blocked/<uid>` an (PAM blockiert ab sofort neue Logins).
   - Agent führt `loginctl lock-session <id>` für alle offenen grafischen Sitzungen des Benutzers aus.
   - Startet die konfigurierbare **Karenzzeit** (Standard: `2 Minuten`, konfigurierbar auf `0` für sofortiges Beenden).
3. **Beenden der Sitzung nach Karenzzeit:**
   - Ist die Sperre nach Ablauf der Karenzzeit noch aktiv (keine Bonuszeit/Entsperrung erfolgt), beendet der Agent die offenen Sitzungen sauber per `loginctl terminate-session <id>`.
   - Entsperrt das Kind während der Karenzzeit den Bildschirm manuell, sperrt der Agent beim nächsten 10-Sekunden-Tick sofort erneut (`lock-session`), ohne den Karenzzeit-Timer zurückzusetzen.
   - Wird innerhalb der Karenzzeit Bonuszeit gewährt oder die Sperre aufgehoben, wird der Timer abgebrochen, `/run/screentime/blocked/<uid>` entfernt und `loginctl unlock-session <id>` aufgerufen.

### 3. Verhalten beim Booten
Die systemd-Unit des Agents setzt `Before=display-manager.service`. Beim Start lädt der Agent sofort die gecachte `policy.json` und `usage-YYYY-MM-DD.json` und legt für bereits gesperrte Benutzer unmittelbar `/run/screentime/blocked/<uid>` an, bevor der grafische Login erscheint.

## Betrachtete Alternativen

1. **Direkte D-Bus-Anbindung über Go-D-Bus-Bibliothek statt `loginctl`:**
   - *Vorteil:* Event-basiert ohne Subprozess alle 10 Sekunden.
   - *Nachteil:* Zusätzliche Abhängigkeit und komplexerer Code für ein Intervall von 10 Sekunden. `loginctl` ist auf jedem `systemd`-System (Arch, CachyOS, Ubuntu) garantiert vorhanden und extrem einfach testbar (über ein kleines Go-Interface `SessionManager` mit Mock für Unit-Tests; ein späterer Wechsel auf direktes D-Bus bleibt jederzeit lokal gekapselt möglich).
2. **Nur `lock-session` ohne `terminate-session`:**
   - *Nachteil:* Bei manchen Wayland-Compositors ohne eingerichteten `logind`-Lock-Listener greift `lock-session` allein nicht zuverlässig; `terminate-session` sorgt garantiert für Durchsetzung.

## Konsequenzen

- **Positiv:**
  - Funktioniert einheitlich auf GNOME (Ubuntu), KDE Plasma und Hyprland/Sway (Arch/CachyOS).
  - Kein versehentliches Mitrechnen von Suspend/Standby-Phasen oder bereits gesperrten Sessions.
  - Saubere Testbarkeit der gesamten Zeit- und Sperrlogik durch Abstraktion hinter einem `SessionManager`-Interface.
- **Negativ:**
  - Alle 10 Sekunden ein kurzer `loginctl`-Aufruf (vernachlässigbare CPU-Last < 0,1 %).
  - Ungespeicherte Dokumente gehen beim `terminate-session` verloren, wenn der Benutzer die Vorwarnungen (15/5/1 Min) ignoriert – die 2-Minuten-Karenzzeit gibt Eltern jedoch Puffer, um bei Bedarf noch schnell Bonuszeit zu gewähren.
