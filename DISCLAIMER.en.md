# Disclaimer

*Language: **English** · [Deutsch](DISCLAIMER.md)*

**Last updated:** 2026-12-20

## 1. Warranty and Liability

This software is provided under the [GNU AGPL-3.0](LICENSE) **“AS IS”**, without warranty of any kind, express or implied — including without limitation any warranty of freedom from defects, continuous availability, security, or fitness for a particular purpose.

To the maximum extent permitted by applicable law, the authors and contributors shall not be liable for any direct or indirect damages, data loss, system outages, or consequential damages arising from the use, misconfiguration, or inability to use this software.

## 2. Linux System Modifications (PAM, Polkit, systemd)

Setting up the client agent on Linux computers optionally integrates with security- and login-relevant system components (`systemd-logind`, Polkit, PAM):

* **Self-responsible setup:** Carefully review configuration files (`/etc/screentime/agent.toml`, Polkit rules, and PAM entries) before enabling them. When testing PAM changes for the first time, always keep a separate active root/admin shell open and maintain backups.
* **Sudo/admin protection:** Although both the agent and PAM script ignore accounts with `UID < 1000` and members of `sudo`, `wheel`, and `admin` by default and PAM operates fail-open, no guarantee against lockout can be given for non-standard system configurations.
* **Potential loss of unsaved work:** Once the configured grace period expires, the client agent terminates open graphical sessions via `loginctl terminate-session`. Unsaved documents or game progress may be lost.

## 3. No Guarantee Against Bypass / Not a Substitute for Supervision

`screentime` is a technical aid to support family agreements and is **not a substitute for parental guidance or supervision**. With physical access to the computer hardware (e.g., BIOS/UEFI, Live USB boot, changing system clocks if accessible), technical screen-time controls can fundamentally be bypassed.

## 4. Operation and Legal Responsibility

The operator of each self-hosted instance is solely responsible for secure server operation (HTTPS/TLS, access control, backups, timely updates) and compliance with applicable laws (including privacy and personal rights of affected users).
