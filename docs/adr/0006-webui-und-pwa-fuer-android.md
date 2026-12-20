# ADR 0006: Web-Oberfläche als PWA für Desktop und Android

- **Status:** Akzeptiert
- **Datum:** 2026-12-20

## Kontext

Die Bildschirmzeiten, Bonuszeiten und Sofortsperren sollen sowohl im Desktop-Browser als auch schnell und bequem auf einem **Android-Smartphone** gesteuert werden können. Eine separate native Android-App (z. B. Flutter/Kotlin) würde ein zweites Projekt, APK-Builds und laufende Pflege bedeuten, obwohl die benötigten Aktionen sehr überschaubar sind.

## Entscheidung

### 1. Mobile-First-Web-UI als Progressive Web App (PWA)
Das `screentime-server`-Binary bettet eine deutschsprachige, responsive Web-Oberfläche direkt per Go `embed.FS` ein:
- **Zero-Build-Frontend:** Serverseitiges HTML (`html/template`), schlichtes eigenes CSS (Dark/Light-Mode via `prefers-color-scheme`) und minimales Vanilla-JS ohne Node.js-Build-Pipeline und **ohne externe CDNs** (alle Assets lokal ausgeliefert – funktioniert auch offline im reinen Heimnetz und ohne Drittanbieter-Tracking).
- **PWA-Integration für Android:**
  - `/manifest.json` (`display: "standalone"`, App-Name, Theme-Color, lokales SVG/PNG-Icon)
  - Minimaler Service Worker (`/sw.js`), damit Android Chrome/Firefox die Installation auf dem Startbildschirm („App installieren“ / „Zum Startbildschirm hinzufügen“) als vollwertige App ohne Browser-Adressleiste anbietet.

### 2. Fokus auf schnelle Alltagsaktionen (Dashboard)
Die Startseite ist speziell für die Einhand-Bedienung am Smartphone gestaltet – pro Kind eine Karte mit:
- Name, aktueller Status (`Aktiv`, `Frei`, `Gesperrt`) und Online-Indikator der zugeordneten PCs
- Fortschrittsbalken: *Verbraucht / Tageslimit (+ Bonuszeit)* und berechnete **Restzeit heute**
- Große Touch-Buttons für die häufigsten Aktionen:
  - **`+15 Min`**, **`+30 Min`**, **`-15 Min`** (löst sofort SSE-Push an alle Clients des Kindes aus)
  - **`Sperren`** (sofort sperren bis entsperrt / heute) bzw. **`Entsperren`**
- Detailansicht pro Kind: Bearbeitung der **Tageslimits** und **erlaubten Zeitfenster** pro Wochentag (Mo–So) sowie Zuordnung der Client-PCs/Linux-Benutzer.
- Verwaltungsseite für Clients: neuen Kinderrechner anlegen (Token generieren), letzten Kontakt (`last_seen`) prüfen, Token rotieren/löschen.

## Betrachtete Alternativen

1. **Native Android-App (Kotlin / Flutter):**
   - *Vorteil:* Native Widgets/Push-Benachrichtigungen.
   - *Nachteil:* Unverhältnismäßiger Entwicklungs- und Wartungsaufwand für eine einfache Steuerungs-Oberfläche; Sideloading/Signierung von APKs nötig.
2. **SPA-Framework (React / Vue / Svelte) mit separatem Build:**
   - *Nachteil:* Node.js/npm-Toolchain und Dependency-Pflege für 4–5 einfache Seiten nicht gerechtfertigt.

## Konsequenzen

- **Positiv:**
  - Funktioniert sofort auf Android, iOS und Desktop ohne App-Store oder APK-Installation.
  - Keine Frontend-Build-Toolchain (`npm`), keine externen CDN-Abhängigkeiten.
  - Sehr schnelle Ladezeiten und einfache Wartung direkt im Go-Projekt.
- **Negativ:**
  - Keine nativen Android-Homescreen-Widgets oder Push-Anfragen vom Kind ans Handy (im aktuellen Scope nicht benötigt; eine spätere JSON-API für mobile Clients bleibt durch die klare Trennung problemlos möglich).
