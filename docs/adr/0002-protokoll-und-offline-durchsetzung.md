# ADR 0002: Kommunikationsprotokoll (HTTPS + JSON + SSE) und Offline-first-Durchsetzung

- **Status:** Akzeptiert
- **Datum:** 2026-12-20

## Kontext

Zwischen dem NAS-Server und den Kinderrechnern sollen Zeitpläne, Verbrauchsdaten sowie kurzfristige Änderungen (Bonuszeit, Sofortsperre) ausgetauscht werden. Dabei gelten vier Kernanforderungen:
1. **Möglichst einfaches Protokoll** ohne eigene Binärformate oder zusätzliche Broker (wie MQTT).
2. **Sofortiger Push** von Bonuszeit und Sofortsperre vom Smartphone auf den Kinderrechner.
3. **Kein offener Port auf den Kinderrechnern** (Verbindungen werden ausschließlich ausgehend vom Client aufgebaut).
4. **100 % zuverlässige Offline-Durchsetzung:** Wird das WLAN am Kinderrechner getrennt oder offline gebootet, muss das Limit trotzdem exakt eingehalten werden.

## Entscheidung

### 1. Transport & Endpunkte: HTTPS + JSON + Server-Sent Events (SSE)
Alle Kommunikation nutzt Standard-HTTP/HTTPS mit UTF-8-JSON und `Authorization: Bearer <client-token>`. Es gibt genau drei Client-Endpunkte:

1. **`GET /api/v1/client/policy`**
   Liefert die vollständige, aktuelle Policy für alle diesem Client zugeordneten verwalteten Benutzer inklusive heutiger Bonuszeit, Sperrstatus und bereits auf *anderen* PCs verbrauchter Zeit:
   ```json
   {
     "version": 14,
     "server_time": "2026-12-20T15:10:00+01:00",
     "timezone": "Europe/Berlin",
     "date": "2026-12-20",
     "users": {
       "lisa": {
         "profile_id": "lisa",
         "daily_limits_min": { "mon": 60, "tue": 60, "wed": 60, "thu": 60, "fri": 90, "sat": 120, "sun": 120 },
         "windows": {
           "mon": [["15:00", "19:30"]],
           "sat": [["09:00", "20:30"]]
         },
         "bonus_min_today": 30,
         "used_elsewhere_sec": 600,
         "locked_until": null,
         "grace_minutes": 2
       }
     }
   }
   ```
   *(Ein fehlender Wochentag in `daily_limits_min` bedeutet „kein Tageslimit“; `0` bedeutet „Tag gesperrt“. Fehlt ein Wochentag in `windows`, gilt kein Zeitfenster-Limit; ein leeres Array `[]` sperrt den Tag komplett.)*

2. **`POST /api/v1/client/heartbeat`** (alle 30 Sekunden)
   Der Client überträgt seinen **kumulativen lokalen Tagesverbrauch** (Snapshot statt Delta, damit keine Doppelzählung bei Retries entsteht):
   ```json
   {
     "date": "2026-12-20",
     "usage_sec": { "lisa": 2410 },
     "active_users": ["lisa"],
     "locked_users": []
   }
   ```
   Die Antwort enthält `policy_version` sowie pro Benutzer `used_elsewhere_sec`. Weicht `policy_version` von der lokal gecachten Version ab, ruft der Client sofort `GET /api/v1/client/policy` ab.

3. **`GET /api/v1/client/events`** (Server-Sent Events / SSE)
   - Der Client hält eine langlebige HTTP-GET-Verbindung offen (mit explizitem Read-Timeout / Server-Keepalive-Kommentar `: ping` alle 25 Sekunden, damit abgebrochene WLAN-Verbindungen sofort erkannt werden).
   - Bei jeder Änderung im Web-UI (Bonuszeit, Sofortsperre, Zeitplanänderung) sendet der Server sofort:
     ```text
     event: policy_changed
     data: {"version":15}
     ```
   - Der Client reagiert unmittelbar mit `GET /api/v1/client/policy` und wendet die neue Policy sofort an (< 1 Sekunde Latenz).
   - Bei Verbindungsabbruch nutzt der Client exponentielles Backoff (5 s → 10 s → 30 s → max. 60 s).

### 2. Offline-first-Architektur (zentrale Invariante)
Der Agent unterscheidet bei der Durchsetzung **nicht** zwischen „Online-Modus“ und „Offline-Modus“:
- Die letzte empfangene `policy.json` sowie der tägliche lokale Verbrauch (`usage-YYYY-MM-DD.json`) werden atomar (Temp-Datei + `rename`) unter `/var/lib/screentime/` gespeichert.
- Der lokale Evaluierungs-Loop (alle 10 Sekunden) rechnet **immer lokal**:
  $$\text{verbraucht} = \text{lokaler\_verbrauch\_heute} + \text{used\_elsewhere\_sec}$$
  $$\text{verfügbar} = \text{tageslimit\_heute} + \text{bonus\_min\_today}$$
- Server-Kommunikation (Heartbeat & SSE) aktualisiert lediglich den lokalen Zustand – fällt das Netzwerk aus, läuft die Durchsetzung lückenlos und unverändert weiter.
- Ein Tageswechsel (lokale Systemzeit überschreitet `00:00`) setzt den lokalen Tageszähler zurück, verwirft abgelaufene `bonus_min_today` vom Vortag (anhand des `date`-Felds in `policy.json`) und prüft sofort das neue Tages-Zeitfenster.

## Betrachtete Alternativen

1. **WebSockets:**
   - *Nachteil:* Komplexeres Upgrade-Handling, zustandsbehaftete bidirektionale Framings, anfälliger für stille Dead-Sockets ohne eigenes Ping/Pong-Protokoll. SSE + normale HTTP-Requests sind simpler, direkt mit `curl` testbar und trivial hinter Traefik.
2. **Reines HTTP-Polling (ohne SSE):**
   - *Vorteil:* Noch einfacher.
   - *Nachteil:* Bonuszeit oder Sofortsperre wirken erst nach 15–30 Sekunden statt sofort. Da SSE in Go ~40 Zeilen Standardbibliothek (`http.Flusher`) sind und der Heartbeat automatisch als Fallback dient, kombiniert SSE+Heartbeat minimalen Code mit sofortiger Reaktion.
3. **MQTT:**
   - *Nachteil:* Erfordert einen zusätzlichen Broker-Dienst und weitere Infrastruktur.

## Konsequenzen

- **Positiv:**
  - Kein Umgehen durch WLAN-Abschalten oder Offline-Boot möglich.
  - Protokoll ist komplett menschenlesbar und mit `curl` debuggbar.
  - Traefik leitet HTTPS/SSE ohne Spezialkonfiguration durch (Server setzt lediglich `X-Accel-Buffering: no` und flusht regelmäßig).
  - Selbst bei Ausfall von SSE greift spätestens nach 30 Sekunden der reguläre Heartbeat als sicherer Fallback.
- **Negativ:**
  - Ohne Netzwerkverbindung synchronisiert sich der Verbrauch zwischen *mehreren* Kinderrechnern erst wieder nach Reconnect (einzelne PCs bleiben aber lokal korrekt begrenzt).
  - Die lokale Systemuhr des Kinderrechners muss vertrauenswürdig sein (normale Nutzer ohne `sudo` können die Systemzeit auf Linux nicht verstellen; NTP bleibt aktiv).
