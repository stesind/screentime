#!/usr/bin/env bash
# Installiert und konfiguriert screentime-agent per SSH auf einem Linux-Kinderrechner
# (Arch Linux, CachyOS oder Ubuntu).
#
# Beispiel:
#   ./deploy/client/deploy-remote.sh admin@kids-pc.local --users lisa
#   ./deploy/client/deploy-remote.sh admin@kids-pc.local --users lisa,max --enable-pam
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

SERVER_URL="https://screentime.example.com"
MANAGED_USERS=""
TOKEN=""
TOKEN_FILE=""
KEEP_TOKEN=0
SSH_TARGET=""
SSH_PORT=""
ENABLE_PAM=0
SKIP_BUILD=0
COUNT_TTY="false"
BINARY_PATH=""

usage() {
    cat <<EOF
Verwendung: $(basename "$0") <user@host> [Optionen]

Installiert screentime-agent, Polkit-Regel, systemd-Unit, Desktop-Notifier,
agent.toml und Client-Token per SSH auf einem entfernten Linux-Rechner.

Optionen:
  --users <u1,u2>       Kommagetrennte Linux-Benutzernamen fuer managed_users
                        (wird interaktiv abgefragt, falls nicht angegeben)
  --server-url <url>    URL des ScreenTime-Servers (Standard: ${SERVER_URL})
  --token <token>       Client-Token aus der Web-UI (besser: --token-file oder Prompt)
  --token-file <pfad>   Datei, aus der der Client-Token lokal gelesen wird
  --keep-token          Vorhandenen /etc/screentime/token auf dem Zielrechner behalten
                        (ideal fuer Updates oder weitere Benutzer)
  --enable-pam          Aktiviert zusaetzlich den Fail-Open PAM-Login-Blocker
                        (mit .bak-Backup der PAM-Datei)
  --count-tty           Auch TTY-Konsolen als Bildschirmzeit zaehlen (Standard: false)
  --binary <pfad>       Bestimmtes screentime-agent-Binary nutzen
  --skip-build          Kein automatischer Build, falls Binary fehlt
  -p, --port <port>     SSH-Port (Standard: 22)
  -h, --help            Diese Hilfe anzeigen

Beispiele:
  $(basename "$0") admin@lisa-laptop.local --users lisa
  $(basename "$0") admin@192.168.1.42 --users lisa,max --enable-pam
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --users)
            MANAGED_USERS="${2:-}"
            shift 2
            ;;
        --server-url)
            SERVER_URL="${2:-}"
            shift 2
            ;;
        --token)
            TOKEN="${2:-}"
            shift 2
            ;;
        --token-file)
            TOKEN_FILE="${2:-}"
            shift 2
            ;;
        --keep-token)
            KEEP_TOKEN=1
            shift
            ;;
        --enable-pam)
            ENABLE_PAM=1
            shift
            ;;
        --count-tty)
            COUNT_TTY="true"
            shift
            ;;
        --binary)
            BINARY_PATH="${2:-}"
            shift 2
            ;;
        --skip-build)
            SKIP_BUILD=1
            shift
            ;;
        -p|--port)
            SSH_PORT="${2:-}"
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        -*)
            echo "Unbekannte Option: $1" >&2
            usage >&2
            exit 1
            ;;
        *)
            if [ -z "$SSH_TARGET" ]; then
                SSH_TARGET="$1"
            else
                echo "Unerwartetes Argument: $1" >&2
                usage >&2
                exit 1
            fi
            shift
            ;;
    esac
done

if [ -z "$SSH_TARGET" ]; then
    echo "Fehler: SSH-Ziel (<user@host>) fehlt." >&2
    usage >&2
    exit 1
fi

SSH_OPTS=()
if [ -n "$SSH_PORT" ]; then
    SSH_OPTS+=(-p "$SSH_PORT")
fi

# 1. Benutzernamen abfragen & validieren
if [ -z "$MANAGED_USERS" ]; then
    read -rp "Verwaltete Linux-Benutzer auf ${SSH_TARGET} (kommagetrennt, z. B. lisa): " MANAGED_USERS
fi

IFS=',' read -r -a RAW_USERS <<< "$MANAGED_USERS"
TOML_USERS=()
for u in "${RAW_USERS[@]}"; do
    u="$(printf '%s' "$u" | xargs)"
    [ -z "$u" ] && continue
    if [ "$u" = "root" ]; then
        echo "Fehler: 'root' darf nicht in managed_users eingetragen werden." >&2
        exit 1
    fi
    if ! printf '%s' "$u" | grep -Eq '^[a-z_][a-z0-9_-]*\$?$'; then
        echo "Fehler: Ungueltiger Linux-Benutzername: '$u'" >&2
        exit 1
    fi
    TOML_USERS+=("\"${u}\"")
done

if [ "${#TOML_USERS[@]}" -eq 0 ]; then
    echo "Fehler: Mindestens ein Benutzername fuer managed_users ist erforderlich." >&2
    exit 1
fi

MANAGED_USERS_TOML="[$(IFS=', '; echo "${TOML_USERS[*]}")]"

# 2. Client-Token lesen (ohne Ausgabe im Terminal) oder bestehenden Token behalten
if [ "$KEEP_TOKEN" -eq 0 ]; then
    if [ -n "$TOKEN_FILE" ]; then
        if [ ! -r "$TOKEN_FILE" ]; then
            echo "Fehler: Token-Datei nicht lesbar: $TOKEN_FILE" >&2
            exit 1
        fi
        TOKEN="$(tr -d '[:space:]' < "$TOKEN_FILE")"
        if [ -z "$TOKEN" ]; then
            echo "Fehler: Token-Datei ist leer: $TOKEN_FILE" >&2
            exit 1
        fi
    elif [ -z "$TOKEN" ]; then
        read -rsp "Client-Token aus der ScreenTime-Web-UI (leer lassen = vorhandenen Token behalten): " TOKEN
        echo ""
        TOKEN="$(printf '%s' "$TOKEN" | tr -d '[:space:]')"
        if [ -z "$TOKEN" ]; then
            KEEP_TOKEN=1
            echo "    Behalte vorhandenen /etc/screentime/token auf ${SSH_TARGET}."
        fi
    else
        TOKEN="$(printf '%s' "$TOKEN" | tr -d '[:space:]')"
    fi
fi

# 3. Remote-Architektur pruefen & passendes statisches Binary sicherstellen
echo "==> Pruefe SSH-Verbindung und Architektur von ${SSH_TARGET}..."
REMOTE_ARCH="$(ssh "${SSH_OPTS[@]}" "$SSH_TARGET" 'uname -m')"
case "$REMOTE_ARCH" in
    x86_64|amd64)
        TARGET_GOARCH="amd64"
        DEFAULT_BIN="${REPO_ROOT}/bin/screentime-agent"
        ;;
    aarch64|arm64)
        TARGET_GOARCH="arm64"
        DEFAULT_BIN="${REPO_ROOT}/bin/screentime-agent-arm64"
        ;;
    *)
        echo "Fehler: Nicht unterstuetzte Zielarchitektur: ${REMOTE_ARCH}" >&2
        exit 1
        ;;
esac
echo "    Zielarchitektur: ${REMOTE_ARCH} (GOARCH=${TARGET_GOARCH})"

if [ -z "$BINARY_PATH" ]; then
    BINARY_PATH="$DEFAULT_BIN"
fi

if [ ! -f "$BINARY_PATH" ]; then
    if [ "$SKIP_BUILD" -eq 1 ]; then
        echo "Fehler: Binary nicht gefunden unter ${BINARY_PATH} (--skip-build aktiv)." >&2
        exit 1
    fi
    echo "==> Baue statisches Binary fuer linux/${TARGET_GOARCH}..."
    mkdir -p "${REPO_ROOT}/bin"
    VERSION="$(git -C "$REPO_ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
    if command -v go >/dev/null 2>&1; then
        (cd "$REPO_ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH="$TARGET_GOARCH" \
            go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
            -o "$BINARY_PATH" ./cmd/screentime-agent)
    else
        podman run --rm -v "${REPO_ROOT}:/src:Z" -w /src \
            -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH="$TARGET_GOARCH" \
            docker.io/library/golang:1.26-alpine \
            go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
            -o "/src/${BINARY_PATH#${REPO_ROOT}/}" ./cmd/screentime-agent
    fi
fi

# 4. Lokales Staging-Verzeichnis (0700) mit agent.toml & Token vorbereiten
LOCAL_STAGE="$(mktemp -d)"
REMOTE_STAGE=""
cleanup() {
    rm -rf "$LOCAL_STAGE"
    if [ -n "$REMOTE_STAGE" ]; then
        ssh "${SSH_OPTS[@]}" "$SSH_TARGET" "rm -rf -- '${REMOTE_STAGE}'" >/dev/null 2>&1 || true
    fi
}
trap cleanup EXIT

chmod 0700 "$LOCAL_STAGE"
cp "$BINARY_PATH" "${LOCAL_STAGE}/screentime-agent"
chmod 0755 "${LOCAL_STAGE}/screentime-agent"
for f in install-client.sh screentime-agent.service 50-screentime.rules screentime-pam-check screentime-notify screentime-notify.desktop agent.toml.example; do
    cp "${SCRIPT_DIR}/${f}" "${LOCAL_STAGE}/${f}"
done

cat > "${LOCAL_STAGE}/agent.toml" <<EOF
# Automatisch erstellt durch deploy-remote.sh
server_url = "${SERVER_URL%/}"
token_file = "/etc/screentime/token"
state_dir = "/var/lib/screentime"
runtime_dir = "/run/screentime"
managed_users = ${MANAGED_USERS_TOML}
tick_seconds = 10
heartbeat_seconds = 30
count_tty = ${COUNT_TTY}
EOF
chmod 0640 "${LOCAL_STAGE}/agent.toml"

if [ "$KEEP_TOKEN" -eq 0 ]; then
    (
        umask 077
        printf '%s\n' "$TOKEN" > "${LOCAL_STAGE}/token"
    )
fi

cat > "${LOCAL_STAGE}/remote-install.sh" <<'REMOTE_EOF'
#!/usr/bin/env bash
set -euo pipefail
STAGE="$1"
ENABLE_PAM="$2"
KEEP_TOKEN="$3"

"${STAGE}/install-client.sh" "${STAGE}/screentime-agent"

echo "==> Installiere agent.toml..."
install -m 0640 -o root -g _screentime "${STAGE}/agent.toml" /etc/screentime/agent.toml

if [ "$KEEP_TOKEN" = "1" ]; then
    if [ ! -s /etc/screentime/token ]; then
        echo "Fehler: --keep-token gewaehlt, aber /etc/screentime/token fehlt oder ist leer." >&2
        echo "Bitte bei Erstinstallation den Client-Token aus der Web-UI angeben." >&2
        exit 1
    fi
    echo "==> Vorhandener Client-Token unter /etc/screentime/token bleibt unveraendert."
else
    echo "==> Installiere Client-Token..."
    install -m 0600 -o _screentime -g _screentime "${STAGE}/token" /etc/screentime/token
fi

if [ "$ENABLE_PAM" = "1" ]; then
    PAM_LINE="account required pam_exec.so quiet /usr/local/libexec/screentime-pam-check"
    PAM_FILE=""
    if [ -f /etc/pam.d/system-login ]; then
        PAM_FILE="/etc/pam.d/system-login"
    elif [ -f /etc/pam.d/common-account ]; then
        PAM_FILE="/etc/pam.d/common-account"
    fi

    if [ -n "$PAM_FILE" ]; then
        if grep -Fq "/usr/local/libexec/screentime-pam-check" "$PAM_FILE"; then
            echo "==> PAM-Eintrag bereits vorhanden in ${PAM_FILE}"
        else
            BACKUP="${PAM_FILE}.screentime.bak.$(date +%Y%m%d%H%M%S)"
            cp -a "$PAM_FILE" "$BACKUP"
            printf '\n# ScreenTime Fail-Open Login-Blocker\n%s\n' "$PAM_LINE" >> "$PAM_FILE"
            echo "==> PAM-Eintrag hinzugefuegt in ${PAM_FILE} (Backup: ${BACKUP})"
        fi
    else
        echo "WARNUNG: Weder /etc/pam.d/system-login noch /etc/pam.d/common-account gefunden – PAM bitte manuell pruefen." >&2
    fi
fi

echo "==> Aktiviere und starte screentime-agent.service..."
systemctl enable screentime-agent.service
systemctl restart screentime-agent.service
sleep 2
systemctl --no-pager status screentime-agent.service || true
echo ""
echo "==> Letzte Log-Zeilen:"
journalctl -u screentime-agent.service -n 10 --no-pager || true
REMOTE_EOF
chmod 0755 "${LOCAL_STAGE}/remote-install.sh"

# 5. Dateien sicher per tar-ueber-SSH in 0700-Tempverzeichnis uebertragen
echo "==> Uebertrage Binary, Konfiguration und Deployment-Dateien nach ${SSH_TARGET}..."
REMOTE_STAGE="$(ssh "${SSH_OPTS[@]}" "$SSH_TARGET" "sh -c 'umask 077 && mktemp -d /tmp/screentime-deploy.XXXXXX'" | tr -d '\r\n')"
tar -C "$LOCAL_STAGE" -cf - . | ssh "${SSH_OPTS[@]}" "$SSH_TARGET" "tar -C '${REMOTE_STAGE}' -xf -"

# 6. Installation per sudo auf dem Zielrechner ausfuehren (mit echtem TTY fuer sudo-Passwort)
echo "==> Fuehre Installation auf ${SSH_TARGET} aus (sudo-Passwort wird ggf. abgefragt)..."
ssh -t "${SSH_OPTS[@]}" "$SSH_TARGET" "sudo '${REMOTE_STAGE}/remote-install.sh' '${REMOTE_STAGE}' '${ENABLE_PAM}' '${KEEP_TOKEN}'"

echo ""
echo "Fertig! screentime-agent wurde auf ${SSH_TARGET} installiert und gestartet."
