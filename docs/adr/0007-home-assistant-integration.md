# ADR 0007: Home-Assistant-Integration über Admin-REST-API (API-Tokens)

- **Status:** Akzeptiert
- **Datum:** 2026-12-20

## Kontext

Neben der eigenen Mobile-First-PWA soll `screentime` auch in ein bestehendes **Home Assistant** auf demselben NAS eingebunden werden können – sowohl für ein gemeinsames Familien-Dashboard als auch für Automationen (z. B. Kopplung mit einer optionalen Home-Assistant-Family-Link-Integration für ein geräteübergreifendes Tagesbudget zwischen Android und Linux-PCs).

Gleichzeitig sollen zwei Grundprinzipien aus ADR 0001 und ADR 0005 erhalten bleiben:
1. Keine externen Broker-Abhängigkeiten (kein zwingender MQTT-Broker).
2. Kein Einbetten fragiler Google-Family-Link-Browser-Cookies oder Headless-Browser in `screentime-server`.

## Entscheidung

### 1. Dedizierte Admin-REST-API (`/api/v1/admin/*`)
`screentime-server` stellt eine kompakte JSON-REST-API für Home Assistant und Automationen bereit:
- `GET /api/v1/admin/profiles` – Liefert alle Kind-Profile als Map (`profiles.<id>`) inkl. `allowed`, `status`, `reason`, `active`, `manually_locked`, `used_min`, `daily_limit_min`, `bonus_min_today`, `remaining_min` und `online_clients` (ein einziger HTTP-Poll für alle Home-Assistant-Sensoren).
- `GET /api/v1/admin/profiles/{id}` – Einzelstatus eines Kind-Profils.
- `POST /api/v1/admin/profiles/{id}/bonus` – Unterstützt sowohl relative Änderungen (`{"delta_min": 15}`) als auch idempotentes Setzen des heutigen Tagesbonus (`{"set_min": -25}`), ideal um z. B. bereits verbrauchte Handyzeit aus Home Assistant/Family Link ohne Doppelabzug zu synchronisieren.
- `POST /api/v1/admin/profiles/{id}/lock` – Sofortsperre (optional `{"minutes": 60}`, sonst bis Tagesende 23:59:59).
- `POST /api/v1/admin/profiles/{id}/unlock` – Sperre sofort aufheben.

Jede schreibende Aktion erhöht `policy_version` und sendet sofort ein SSE-`policy_changed`-Event an alle verbundenen Kinderrechner (< 1 Sekunde Latenz).

### 2. Getrennte API-Tokens (Least Privilege)
- In den Web-UI-Einstellungen (`/settings`) lassen sich benannte **API-Tokens** (z. B. `Home Assistant`) erstellen und jederzeit widerrufen.
- Wie bei den Client-PC-Tokens wird der Klartext-Token genau **einmal** angezeigt und serverseitig ausschließlich als **SHA-256-Hash** gespeichert (`api_tokens`-Tabelle, Vergleich in konstanter Zeit).
- **Strikte Trennung:** Client-PC-Tokens haben keinen Zugriff auf `/api/v1/admin/*`; Admin-API-Tokens können sich umgekehrt nicht als Kinderrechner an `/api/v1/client/*` authentifizieren.

## Betrachtete Alternativen

1. **MQTT + Home Assistant MQTT Discovery:**
   - *Vorteil:* Push-Updates an Home Assistant ohne Polling.
   - *Nachteil:* Erfordert einen zusätzlichen MQTT-Broker (z. B. Mosquitto) und eine externe Go-MQTT-Bibliothek. Da Home Assistant `rest:` und `rest_command:` nativ mitbringt, ist eine HTTP-JSON-API ohne Zusatzinfrastruktur deutlich schlanker.
2. **Direkte Family-Link-Integration in `screentime`:**
   - *Nachteil:* Google bietet keine offizielle API; Cookie-/Playwright-Workarounds gehören isoliert in optionale Home-Assistant-Integrationen und nicht in das Kern-Binary.

## Konsequenzen

- **Positiv:**
  - Funktioniert sofort mit Home Assistants eingebauten `rest`- und `rest_command`-Integrationen (ohne Custom Component und ohne MQTT-Broker).
  - Dank idempotentem `set_min` lassen sich geräteübergreifende Budgets (z. B. Android + Linux) sauber per Home-Assistant-Automation abbilden.
  - Vollständig kompatibel mit dem ~17 MB Distroless-Container.
- **Negativ:**
  - Sensor-Zustände in Home Assistant aktualisieren sich per Polling (z. B. alle 30 Sekunden); Steuerbefehle (Bonus, Sperre, Entsperren) wirken jedoch sofort per SSE.
