#!/usr/bin/env bash
# Transparentes, idempotentes Setup-Skript fuer screentime-agent auf Arch Linux, CachyOS & Ubuntu.
# Aufruf als root (z. B. sudo ./install-client.sh /pfad/zu/screentime-agent).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BINARY_SRC="${1:-${SCRIPT_DIR}/../../bin/screentime-agent}"

if [ "$(id -u)" -ne 0 ]; then
    echo "Fehler: Bitte mit sudo / als root ausfuehren." >&2
    exit 1
fi

if [ ! -f "$BINARY_SRC" ]; then
    echo "Fehler: Binary nicht gefunden unter: $BINARY_SRC" >&2
    echo "Baue zuerst das statische Binary mit 'make build' oder uebergib den Pfad als 1. Argument." >&2
    exit 1
fi

echo "==> 1. Lege unprivilegiertes Dienstkonto _screentime an (falls nicht vorhanden)..."
if ! id -u _screentime >/dev/null 2>&1; then
    NOLOGIN="/usr/sbin/nologin"
    [ -x "$NOLOGIN" ] || NOLOGIN="/sbin/nologin"
    [ -x "$NOLOGIN" ] || NOLOGIN="/bin/false"
    useradd --system --no-create-home --home-dir /nonexistent --shell "$NOLOGIN" --user-group _screentime
fi

echo "==> 2. Installiere Binary, Polkit-Regel, PAM-Check, Systemd-Unit und User-Notifier..."
install -m 0755 -o root -g root "$BINARY_SRC" /usr/local/bin/screentime-agent
install -d -m 0755 /usr/local/libexec
install -m 0755 -o root -g root "${SCRIPT_DIR}/screentime-pam-check" /usr/local/libexec/screentime-pam-check
install -m 0755 -o root -g root "${SCRIPT_DIR}/screentime-notify" /usr/local/bin/screentime-notify
install -d -m 0755 /etc/xdg/autostart
install -m 0644 -o root -g root "${SCRIPT_DIR}/screentime-notify.desktop" /etc/xdg/autostart/screentime-notify.desktop

install -d -m 0755 /etc/polkit-1/rules.d
install -m 0644 -o root -g root "${SCRIPT_DIR}/50-screentime.rules" /etc/polkit-1/rules.d/50-screentime.rules

install -m 0644 -o root -g root "${SCRIPT_DIR}/screentime-agent.service" /etc/systemd/system/screentime-agent.service

echo "==> 3. Lege /etc/screentime Konfiguration an..."
install -d -m 0750 -o root -g _screentime /etc/screentime
if [ ! -f /etc/screentime/agent.toml ]; then
    install -m 0640 -o root -g _screentime "${SCRIPT_DIR}/agent.toml.example" /etc/screentime/agent.toml
    echo "    Vorlage erstellt: /etc/screentime/agent.toml (bitte server_url & managed_users anpassen!)"
fi
if [ ! -f /etc/screentime/token ]; then
    install -m 0600 -o _screentime -g _screentime /dev/null /etc/screentime/token
    echo "    Leere Token-Datei erstellt: /etc/screentime/token (bitte Client-Token aus dem Web-UI eintragen!)"
fi

systemctl daemon-reload

echo ""
echo "=================================================================="
echo "Installation abgeschlossen! Naechste Schritte:"
echo "1. /etc/screentime/agent.toml bearbeiten (server_url, managed_users)"
echo "2. Client-Token aus dem Web-UI in /etc/screentime/token speichern:"
echo "     sudo sh -c 'printf \"%s\\n\" \"DEIN-TOKEN\" > /etc/screentime/token'"
echo "     sudo chown _screentime:_screentime /etc/screentime/token && sudo chmod 600 /etc/screentime/token"
echo "3. Dienst aktivieren & starten:"
echo "     sudo systemctl enable --now screentime-agent.service"
echo "     journalctl -u screentime-agent.service -f"
echo ""
echo "4. Optional (empfohlen): PAM-Login-Blocker aktivieren (Fail-Open):"
if [ -f /etc/pam.d/system-login ]; then
    echo "   [Arch / CachyOS erkannt] In /etc/pam.d/system-login hinzufuegen:"
    echo "     account required pam_exec.so quiet /usr/local/libexec/screentime-pam-check"
elif [ -f /etc/pam.d/common-account ]; then
    echo "   [Ubuntu / Debian erkannt] In /etc/pam.d/common-account hinzufuegen:"
    echo "     account required pam_exec.so quiet /usr/local/libexec/screentime-pam-check"
else
    echo "   Im PAM-account-Stack des Display-Managers hinzufuegen:"
    echo "     account required pam_exec.so quiet /usr/local/libexec/screentime-pam-check"
fi
echo "   (Tipp: Zum Testen zuerst eine zweite Root-/Admin-Shell offen lassen!)"
echo "=================================================================="
