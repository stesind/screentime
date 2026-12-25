# Privacy Notice

*Language: **English** · [Deutsch](PRIVACY.md)*

**Last updated:** 2026-12-25

This software (**screentime**) is a strictly **self-hosted application** designed to run on your own hardware (e.g., a private home NAS). The author/project does **not operate any central service**, receives **no data** from your installation, and uses **no telemetry, analytics, or third-party services**.

The data controller (where applicable under GDPR or similar laws) is solely the individual operating `screentime` on their own server.

## 1. Data Processed and Stored Locally

All data remains exclusively in the local SQLite database on your own server (`/data/screentime.db`) and as a local offline cache on connected Linux clients (`/var/lib/screentime/` and volatile runtime state under `/run/screentime/`):

* **Parent/Admin accounts:** Username, optional email address, Argon2id password hash (empty until an email invitation is accepted), creation timestamp, and server-side session token hashes (`screentime_session` cookie). When 2FA is enabled, additionally the TOTP secret (plaintext in the local SQLite DB, file mode `0600`), SHA-256 hashes of recovery codes, and short-lived hashed 2FA challenges. Email invitations and password resets store only short-lived SHA-256 token hashes and expiry timestamps; plaintext links exist only in the sent email. Email addresses can be changed or removed in the settings.
* **Child profiles & rules:** Chosen display name, daily limits, allowed time windows, grace period, daily bonus minutes, and optional lock timestamp (`locked_until`).
* **Client computers & mappings:** Computer name, SHA-256 hash of the client Bearer token, last contact timestamp (`last_seen`), and mapping of Linux usernames to child profiles.
* **Usage data (aggregated):** Cumulative daily screen time in seconds per child profile, client, and date, plus current active/locked state.
* **API tokens (optional, e.g., for Home Assistant):** Token name, SHA-256 hash, and last access timestamp.

## 2. Data Explicitly NOT Collected

* No screenshots, no keylogging, no camera or microphone data.
* No browsing history, no visited URLs, no DNS queries.
* No lists of running apps, games, or opened files.
* No location data.
* No transmission to external servers, clouds, or CDNs — all stylesheets, scripts, and icons are served locally from your own instance.
* **Exception only when email delivery is configured:** If the instance operator configures an SMTP server (e.g. a Mailjet/provider account), sending invitation or password reset emails transmits only the recipient email address, username, and invitation/reset link to that SMTP server. The operator chooses the SMTP provider and is responsible for its privacy/DPA terms; without SMTP configuration, no such transmission occurs.

## 3. Cookies & Browser Storage

The web UI uses only **strictly necessary functional cookies and local browser storage**: `screentime_session` (`HttpOnly`, `SameSite=Lax`, `Secure` over HTTPS) for authentication, optionally the short-lived 2FA challenge cookie (`screentime_2fa`, path `/login`, valid for 5 minutes), optionally `screentime_lang` to remember your chosen UI language (`de`/`en`), and optionally `screentime_theme` in `localStorage` for your theme preference (Auto/Light/Dark). When installed as a PWA, the browser service worker caches static UI assets (CSS/JS/icons) locally. No tracking or advertising cookies are used.

## 4. Log Files

Server and client agent write technical operational and error logs to local standard output (`stdout`/systemd journal). These may include client IP addresses (for in-memory login and password-reset rate limiting), usernames listed in `managed_users`, and timestamps of lock or sync events. Passwords, plaintext tokens, invitation/reset links, and SMTP credentials are never logged.

## 5. Deletion and Retention

* Local daily usage files on Linux clients (`usage-YYYY-MM-DD.json`) are automatically pruned after 14 days.
* Invitation and password reset tokens expire and are removed from the database after use or during cleanup. Email addresses can be changed/removed in the settings.
* On the server, profiles, clients, parent accounts (except the last remaining one), and API tokens can be deleted at any time via the web UI; all data can be completely erased by deleting the SQLite database file (`screentime.db`).

*(Note: This privacy notice describes the actual technical data processing of the software for private self-hosted operation and does not constitute individual legal advice.)*
