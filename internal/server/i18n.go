package server

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

const langCookieName = "screentime_lang"

// normalizeLang converts any locale/code to "de" or "en".
func normalizeLang(code string) string {
	c := strings.ToLower(strings.TrimSpace(code))
	if strings.HasPrefix(c, "en") {
		return "en"
	}
	if strings.HasPrefix(c, "de") {
		return "de"
	}
	return ""
}

// detectLang determines the UI language from the screentime_lang cookie or Accept-Language header.
// Defaults to "de".
func detectLang(r *http.Request) string {
	if c, err := r.Cookie(langCookieName); err == nil {
		if l := normalizeLang(c.Value); l != "" {
			return l
		}
	}
	al := strings.ToLower(r.Header.Get("Accept-Language"))
	if al != "" {
		// Walk comma-separated Accept-Language preferences in client priority order.
		for _, part := range strings.Split(al, ",") {
			tag := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
			if l := normalizeLang(tag); l != "" {
				return l
			}
		}
	}
	return "de"
}

func setLangCookie(w http.ResponseWriter, lang string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     langCookieName,
		Value:    lang,
		Path:     "/",
		MaxAge:   365 * 24 * 3600,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// safeRedirectTarget ensures next is a relative local path (prevents open redirects).
func safeRedirectTarget(next string) string {
	next = strings.TrimSpace(next)
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\r\n") {
		return "/"
	}
	return next
}

// T looks up a translated string for lang ("de" or "en") and formats optional arguments.
func T(lang, key string, args ...any) string {
	cat, ok := translations[lang]
	if !ok {
		cat = translations["de"]
	}
	msg, ok := cat[key]
	if !ok {
		msg = translations["de"][key]
	}
	if msg == "" {
		return key
	}
	if len(args) > 0 {
		return fmt.Sprintf(msg, args...)
	}
	return msg
}

func weekdayLabel(lang, key string) string {
	return T(lang, "weekday."+key)
}

func formatDurationLocalized(lang string, sec int) string {
	if sec < 0 {
		return "∞"
	}
	totalMin := (sec + 59) / 60
	if sec == 0 {
		totalMin = 0
	}
	h := totalMin / 60
	m := totalMin % 60
	if lang == "en" {
		if h > 0 {
			return fmt.Sprintf("%dh %dm", h, m)
		}
		return fmt.Sprintf("%dm", m)
	}
	if h > 0 {
		return fmt.Sprintf("%d Std %d Min", h, m)
	}
	return fmt.Sprintf("%d Min", m)
}

func formatRetryAfterLocalized(lang string, d time.Duration) string {
	secs := int(d.Seconds()) + 1
	if secs < 60 {
		if lang == "en" {
			return fmt.Sprintf("%d seconds", secs)
		}
		return fmt.Sprintf("%d Sekunden", secs)
	}
	mins := (secs + 59) / 60
	if lang == "en" {
		return fmt.Sprintf("%d minutes", mins)
	}
	return fmt.Sprintf("%d Minuten", mins)
}

func formatDateLocalized(lang string, t time.Time) string {
	if lang == "en" {
		return t.Format("2006-01-02")
	}
	return t.Format("02.01.2006")
}

func formatDateTimeLocalized(lang string, t time.Time) string {
	if lang == "en" {
		return t.Format("2006-01-02 15:04:05")
	}
	return t.Format("02.01.2006 15:04:05")
}

var translations = map[string]map[string]string{
	"de": {
		// Navigation & common
		"nav.dashboard":        "Übersicht",
		"nav.clients":          "Rechner",
		"nav.settings":         "Einstellungen",
		"nav.help":             "Anleitung & Hilfe",
		"nav.menu":             "Menü",
		"nav.logout":           "Abmelden",
		"menu.theme":           "Design",
		"menu.language":        "Sprache",
		"help.title":           "Anleitung & Hilfe",
		"help.heading":         "Anleitung & Schnellstart",
		"footer.legal":         "Lizenz, Datenschutz & Haftungsausschluss",
		"theme.auto":           "Auto",
		"theme.light":          "Hell",
		"theme.dark":           "Dunkel",
		"theme.title":          "Darstellung umschalten (Auto / Hell / Dunkel)",
		"pw.show":              "Passwort anzeigen",
		"pw.hide":              "Passwort verbergen",
		"common.back":          "← Zurück",
		"common.back_overview": "← Übersicht",
		"common.back_login":    "← Anmeldung",
		"common.save":          "Speichern",
		"common.copy":          "Token kopieren",
		"common.copied":        "Kopiert!",
		"common.remove":        "Entfernen",
		"common.never":         "noch nie",
		"common.online":        "Online",
		"common.offline":       "Offline",

		// Weekdays
		"weekday.mon": "Montag",
		"weekday.tue": "Dienstag",
		"weekday.wed": "Mittwoch",
		"weekday.thu": "Donnerstag",
		"weekday.fri": "Freitag",
		"weekday.sat": "Samstag",
		"weekday.sun": "Sonntag",

		// Short weekdays
		"weekday_short.mon": "Mo",
		"weekday_short.tue": "Di",
		"weekday_short.wed": "Mi",
		"weekday_short.thu": "Do",
		"weekday_short.fri": "Fr",
		"weekday_short.sat": "Sa",
		"weekday_short.sun": "So",

		// Setup & Login
		"setup.title":            "Einrichtung",
		"setup.heading":          "ScreenTime einrichten",
		"setup.desc":             "Erstelle das erste Eltern-Konto. Diese Seite wird danach dauerhaft gesperrt.",
		"setup.username":         "Benutzername",
		"setup.email":            "E-Mail-Adresse (optional)",
		"setup.email_ph":         "z. B. eltern@example.com",
		"setup.password":         "Passwort (mind. 8 Zeichen)",
		"setup.password_confirm": "Passwort wiederholen",
		"setup.submit":           "Eltern-Konto anlegen",
		"setup.err_user":         "Bitte einen Benutzernamen eingeben.",
		"setup.err_email":        "Bitte eine gültige E-Mail-Adresse eingeben.",
		"setup.err_pass_len":     "Das Passwort muss mindestens 8 Zeichen lang sein.",
		"setup.err_pass_match":   "Die Passwörter stimmen nicht überein.",
		"setup.err_create":       "Konto konnte nicht angelegt werden.",
		"setup.flash_created":    "Eltern-Konto wurde angelegt.",

		"login.title":           "Anmeldung",
		"login.heading":         "ScreenTime Anmeldung",
		"login.username":        "Benutzername",
		"login.password":        "Passwort",
		"login.submit":          "Anmelden",
		"login.err_ratelimit":   "Zu viele Fehlversuche. Bitte in %s erneut versuchen.",
		"login.err_invalid":     "Benutzername oder Passwort ungültig.",
		"login2fa.title":        "Zwei-Faktor-Anmeldung",
		"login2fa.heading":      "Zwei-Faktor-Anmeldung",
		"login2fa.desc":         "Bitte gib den 6-stelligen Code aus deiner Authenticator-App oder einen Wiederherstellungscode ein.",
		"login2fa.code":         "Code",
		"login2fa.code_ph":      "123456 oder Wiederherstellungscode",
		"login2fa.submit":       "Bestätigen",
		"login2fa.back":         "Zurück zur Anmeldung",
		"login2fa.err_invalid":  "Code ungültig. Bitte erneut versuchen.",
		"login.forgot":          "Passwort vergessen?",
		"login.flash_loggedout": "Erfolgreich abgemeldet.",

		// Forgot password, invitation & password reset
		"forgot.title":         "Passwort vergessen",
		"forgot.heading":       "Passwort zurücksetzen",
		"forgot.desc":          "Gib die E-Mail-Adresse deines Eltern-Kontos ein. Wenn ein Konto mit dieser Adresse existiert, senden wir dir einen Link zum Zurücksetzen.",
		"forgot.email":         "E-Mail-Adresse",
		"forgot.email_ph":      "eltern@example.com",
		"forgot.submit":        "Reset-Link senden",
		"forgot.flash_sent":    "Wenn ein Konto mit dieser E-Mail-Adresse existiert, wurde ein Link zum Zurücksetzen versendet.",
		"forgot.err_invalid":   "Bitte eine gültige E-Mail-Adresse eingeben.",
		"forgot.err_ratelimit": "Zu viele Anfragen. Bitte in %s erneut versuchen.",
		"forgot.err_disabled":  "Der E-Mail-Versand ist auf dieser Instanz nicht konfiguriert.",
		"forgot.disabled":      "Der E-Mail-Versand ist auf dieser Instanz nicht konfiguriert. Wende dich an die Person, die ScreenTime betreibt.",

		"invite.title":            "Einladung",
		"invite.heading":          "ScreenTime-Einladung",
		"invite.desc":             "Du wurdest eingeladen, ein Eltern-Konto einzurichten. Wähle jetzt dein Passwort.",
		"invite.for_account":      "Konto: %s (%s)",
		"invite.password":         "Passwort (mind. 8 Zeichen)",
		"invite.password_confirm": "Passwort wiederholen",
		"invite.submit":           "Passwort setzen & Einladung annehmen",
		"invite.err_invalid":      "Diese Einladung ist ungültig oder abgelaufen.",
		"invite.err_pass_len":     "Das Passwort muss mindestens 8 Zeichen lang sein.",
		"invite.err_pass_match":   "Die Passwörter stimmen nicht überein.",
		"invite.err_save":         "Passwort konnte nicht gespeichert werden.",
		"invite.flash_done":       "Einladung angenommen. Du kannst dich jetzt anmelden.",

		"reset.title":            "Passwort zurücksetzen",
		"reset.heading":          "Neues Passwort wählen",
		"reset.desc":             "Wähle ein neues Passwort für dein Eltern-Konto. Alle aktiven Sitzungen werden abgemeldet.",
		"reset.password":         "Neues Passwort (mind. 8 Zeichen)",
		"reset.password_confirm": "Neues Passwort wiederholen",
		"reset.submit":           "Neues Passwort speichern",
		"reset.request_new":      "Neuen Link anfordern",
		"reset.err_invalid":      "Dieser Link ist ungültig oder abgelaufen. Fordere einen neuen Link an.",
		"reset.err_pass_len":     "Das Passwort muss mindestens 8 Zeichen lang sein.",
		"reset.err_pass_match":   "Die Passwörter stimmen nicht überein.",
		"reset.err_save":         "Passwort konnte nicht gespeichert werden.",
		"reset.flash_done":       "Passwort wurde geändert. Du kannst dich jetzt anmelden.",

		"email.invite_subject": "Einladung zu ScreenTime für %s",
		"email.invite_body":    "Hallo,\n\ndu wurdest eingeladen, ein Eltern-Konto bei ScreenTime für den Benutzernamen „%s“ einzurichten.\n\nSetze dein Passwort über diesen Link (gültig für 7 Tage):\n%s\n\nFalls du diese Einladung nicht erwartet hast, kannst du sie ignorieren.\n",
		"email.reset_subject":  "Passwort zurücksetzen für ScreenTime",
		"email.reset_body":     "Hallo,\n\nfür dein ScreenTime-Konto „%s“ wurde ein neues Passwort angefordert.\n\nWähle dein neues Passwort über diesen Link (gültig für 1 Stunde):\n%s\n\nFalls du dies nicht angefordert hast, kannst du diese E-Mail ignorieren; dein Passwort bleibt unverändert.\n",

		// Dashboard
		"dash.title":             "Übersicht",
		"dash.heading":           "Bildschirmzeit heute",
		"dash.as_of":             "Stand %s",
		"dash.add_child":         "+ Kind anlegen",
		"dash.empty_title":       "Noch keine Kinder-Profile angelegt",
		"dash.empty_desc":        "Lege zuerst ein Kind-Profil mit Tageslimits & Zeitfenstern an und verbinde danach unter Rechner den ersten Kinder-PC.",
		"dash.empty_cta":         "Erstes Profil erstellen",
		"dash.status.idle":       "Frei",
		"dash.status.active":     "Aktiv",
		"dash.status.locked":     "Gesperrt",
		"dash.status.window":     "Zeitfenster",
		"dash.status.exhausted":  "Aufgebraucht",
		"dash.sub.ready":         "Bereit",
		"dash.sub.manual_lock":   "Manuell gesperrt",
		"dash.sub.day_blocked":   "Heute kein Zugang",
		"dash.sub.next_window":   "Nächstes Fenster ab %s Uhr",
		"dash.sub.outside_win":   "Außerhalb des Zeitfensters",
		"dash.sub.daily_limit":   "Tageslimit erreicht",
		"dash.sub.active_on":     "Aktiv auf %s",
		"dash.rem_unlimited":     "Unbegrenzt",
		"dash.rem_zero":          "0 Min verbleibend",
		"dash.rem_value":         "%s verbleibend",
		"dash.used_label":        "Verbraucht: %s",
		"dash.limit_label":       "Limit: %s",
		"dash.bonus_unit":        "%+d Min",
		"dash.no_daily_limit":    "Heute verbraucht: %s · Kein Tageslimit",
		"dash.btn_plus15":        "+15 Min",
		"dash.btn_plus30":        "+30 Min",
		"dash.btn_minus15":       "-15 Min",
		"dash.btn_lock":          "Sofort sperren",
		"dash.btn_unlock":        "Entsperren",
		"dash.btn_schedule":      "Zeitplan",
		"dash.flash_bonus":       "Zeit um %+d Min angepasst (Push gesendet).",
		"dash.flash_locked":      "Sofortsperre aktiv (Push gesendet).",
		"dash.flash_unlocked":    "Sperre aufgehoben (Push gesendet).",
		"dash.err_bonus_invalid": "Ungültige Bonuszeit.",
		"dash.err_bonus_save":    "Bonuszeit konnte nicht gespeichert werden.",
		"dash.err_lock":          "Profil konnte nicht gesperrt werden.",
		"dash.err_unlock":        "Sperre konnte nicht aufgehoben werden.",
		"dash.week_heading":      "Letzte 7 Tage",
		"dash.week_total":        "Gesamt: %s",
		"dash.week_avg":          "Ø %s/Tag",
		"dash.week_empty":        "Noch keine Nutzung in den letzten 7 Tagen",
		"dash.week_day_empty":    "Keine Nutzung",
		"dash.week_limit_line":   "Limit %s",

		// Profile form
		"profile.title_new":        "Neues Profil",
		"profile.heading_new":      "Neues Kind-Profil",
		"profile.title_edit":       "Zeitplan %s",
		"profile.heading_edit":     "Zeitplan: %s",
		"profile.name":             "Name des Kindes",
		"profile.name_placeholder": "z. B. Lisa",
		"profile.grace":            "Karenzzeit nach Sperre (Minuten bis Sitzung beendet wird, 0 = sofort)",
		"profile.schedule_heading": "Wochenplan",
		"profile.hint_limit_label": "Tageslimit (Min):",
		"profile.hint_limit":       "leer = kein Limit, 0 = Tag gesperrt.",
		"profile.hint_win_label":   "Zeitfenster:",
		"profile.hint_win":         "z. B. 15:00-19:30 oder mehrere mit Komma 09:00-12:00, 15:00-20:00; leer = keine Einschränkung; - = Tag gesperrt.",
		"profile.col_day":          "Wochentag",
		"profile.col_limit":        "Tageslimit (Min)",
		"profile.col_windows":      "Erlaubte Zeitfenster",
		"profile.ph_unlimited":     "unbegrenzt",
		"profile.ph_window":        "z. B. 15:00-19:30",
		"profile.mapped_heading":   "Zugeordnete Rechner & Linux-Benutzer",
		"profile.mapped_empty":     "Diesem Profil ist noch kein Kinderrechner zugeordnet. Zuordnungen können unter Rechner gepflegt werden.",
		"profile.manage_clients":   "Rechner verwalten",
		"profile.delete_heading":   "Profil löschen",
		"profile.delete_desc":      "Entfernt dieses Kind-Profil inklusive seiner Zuordnungen und Tagesverbräuche.",
		"profile.delete_confirm":   "Profil wirklich löschen?",
		"profile.delete_btn":       "Profil löschen",
		"profile.flash_saved":      "Zeitplan gespeichert.",
		"profile.flash_deleted":    "Profil gelöscht.",
		"profile.err_exists":       "Ein Profil mit diesem Namen/Kürzel existiert bereits.",
		"profile.err_delete":       "Profil konnte nicht gelöscht werden.",

		// Clients
		"clients.title":            "Rechner",
		"clients.heading":          "Kinderrechner (Clients)",
		"clients.new_token_title":  "Neuer Client-Token für „%s“",
		"clients.new_token_desc":   "Dieser Token wird nur einmal angezeigt. Speichere ihn auf dem Kinderrechner unter /etc/screentime/token (Rechte 0600, Besitzer _screentime).",
		"clients.add_heading":      "Neuen Rechner hinzufügen",
		"clients.name_label":       "Rechnername",
		"clients.name_placeholder": "z. B. Kinder-Laptop (CachyOS)",
		"clients.add_btn":          "Rechner anlegen & Token erzeugen",
		"clients.empty":            "Noch keine Kinderrechner angelegt.",
		"clients.last_seen":        "Letzter Kontakt: %s",
		"clients.mapped_users":     "Zugeordnete Linux-Benutzer:",
		"clients.mapped_none":      "Noch keine Benutzer zugeordnet.",
		"clients.linux_user_label": "Linux-Benutzername",
		"clients.linux_user_ph":    "z. B. lisa",
		"clients.profile_label":    "Kind-Profil",
		"clients.map_btn":          "Zuordnen",
		"clients.rotate_confirm":   "Neuen Token erzeugen? Der alte Token wird sofort ungültig.",
		"clients.rotate_btn":       "Token rotieren",
		"clients.delete_confirm":   "Rechner wirklich löschen?",
		"clients.delete_btn":       "Rechner löschen",
		"clients.flash_created":    "Rechner angelegt.",
		"clients.flash_rotated":    "Neuer Token erstellt (alter Token ist sofort ungültig).",
		"clients.flash_deleted":    "Rechner gelöscht.",
		"clients.flash_mapped":     "Benutzer zugeordnet.",
		"clients.flash_unmapped":   "Zuordnung entfernt.",
		"clients.err_rotate":       "Token konnte nicht rotiert werden.",
		"clients.err_delete":       "Rechner konnte nicht gelöscht werden.",
		"clients.err_unmap":        "Zuordnung konnte nicht entfernt werden.",

		// Settings
		"settings.title":                          "Einstellungen",
		"settings.heading":                        "Einstellungen",
		"settings.pw_heading":                     "Passwort ändern (%s)",
		"settings.pw_desc":                        "Nach dem Ändern werden alle anderen aktiven Sitzungen automatisch abgemeldet.",
		"settings.pw_current":                     "Aktuelles Passwort",
		"settings.pw_new":                         "Neues Passwort (mind. 8 Zeichen)",
		"settings.pw_confirm":                     "Neues Passwort wiederholen",
		"settings.pw_submit":                      "Passwort speichern",
		"settings.pw_err_wrong":                   "Aktuelles Passwort ist falsch.",
		"settings.pw_err_len":                     "Neues Passwort muss mindestens 8 Zeichen lang sein.",
		"settings.pw_err_match":                   "Passwörter stimmen nicht überein.",
		"settings.pw_err_save":                    "Passwort konnte nicht gespeichert werden.",
		"settings.pw_flash_saved":                 "Passwort geändert. Andere Sitzungen wurden abgemeldet.",
		"settings.email_heading":                  "E-Mail-Adresse",
		"settings.email_desc":                     "Mit einer hinterlegten E-Mail-Adresse kannst du dein Passwort per E-Mail zurücksetzen. Änderungen erfordern dein aktuelles Passwort.",
		"settings.email_current":                  "Aktuell: %s",
		"settings.email_none":                     "Keine E-Mail-Adresse hinterlegt.",
		"settings.email_label":                    "Neue E-Mail-Adresse",
		"settings.email_ph":                       "eltern@example.com",
		"settings.email_password":                 "Aktuelles Passwort",
		"settings.email_submit":                   "E-Mail-Adresse speichern",
		"settings.email_flash_saved":              "E-Mail-Adresse gespeichert.",
		"settings.email_err_invalid":              "Bitte eine gültige E-Mail-Adresse eingeben.",
		"settings.email_err_exists":               "Diese E-Mail-Adresse wird bereits verwendet.",
		"settings.email_err_password":             "Aktuelles Passwort ist falsch.",
		"settings.email_err_save":                 "E-Mail-Adresse konnte nicht gespeichert werden.",
		"settings.totp_heading":                   "Zwei-Faktor-Authentifizierung (TOTP)",
		"settings.totp_desc":                      "Schütze dein Eltern-Konto zusätzlich mit einer Authenticator-App.",
		"settings.totp_status_enabled":            "2FA ist aktiv",
		"settings.totp_status_disabled":           "2FA ist nicht aktiv",
		"settings.totp_setup_btn":                 "2FA einrichten",
		"settings.totp_pending_desc":              "Scanne den QR-Code mit deiner Authenticator-App (z. B. Aegis, FreeOTP, Google Authenticator) oder nutze Schlüssel/otpauth-URL und bestätige mit dem 6-stelligen Code.",
		"settings.totp_qr_hint":                   "QR-Code in der Authenticator-App scannen",
		"settings.totp_secret_label":              "Geheimer Schlüssel (Base32)",
		"settings.totp_uri_label":                 "otpauth-URL",
		"settings.totp_code":                      "6-stelliger Code",
		"settings.totp_code_or_recovery":          "6-stelliger Code oder Wiederherstellungscode",
		"settings.totp_enable_btn":                "2FA aktivieren",
		"settings.totp_current_password":          "Aktuelles Passwort",
		"settings.totp_disable_btn":               "2FA deaktivieren",
		"settings.totp_recovery_notice":           "Wiederherstellungscodes – jetzt sichern!",
		"settings.totp_recovery_desc":             "Diese Codes werden nur einmal angezeigt. Jeder Code kann einmal für die Anmeldung verwendet werden, falls du keinen Zugriff auf deine Authenticator-App hast.",
		"settings.totp_flash_setup":               "2FA-Einrichtung gestartet. Bitte Code bestätigen.",
		"settings.totp_flash_enabled":             "2FA wurde aktiviert.",
		"settings.totp_flash_disabled":            "2FA wurde deaktiviert.",
		"settings.totp_err_enabled":               "2FA ist bereits aktiv.",
		"settings.totp_err_setup":                 "Keine laufende 2FA-Einrichtung gefunden.",
		"settings.totp_err_code":                  "Ungültiger Code.",
		"settings.totp_err_password":              "Aktuelles Passwort ist falsch.",
		"settings.totp_err_save":                  "2FA-Konfiguration konnte nicht gespeichert werden.",
		"settings.admins_heading":                 "Eltern-Konten",
		"settings.admins_desc":                    "Alle Eltern-Konten haben dieselben Rechte. Mindestens ein Konto muss bestehen bleiben; das aktuell angemeldete Konto kann nicht gelöscht werden.",
		"settings.admins_created":                 "Erstellt: %s",
		"settings.admins_you":                     "aktuelles Konto",
		"settings.admins_add_heading":             "Weiteres Eltern-Konto anlegen",
		"settings.admins_pending":                 "Einladung offen",
		"settings.admins_username":                "Benutzername",
		"settings.admins_username_ph":             "z. B. mama",
		"settings.admins_password":                "Passwort (mind. 8 Zeichen)",
		"settings.admins_password_confirm":        "Passwort wiederholen",
		"settings.admins_create_btn":              "Eltern-Konto anlegen",
		"settings.admins_delete_confirm":          "Eltern-Konto wirklich löschen? Alle aktiven Sitzungen dieses Kontos werden abgemeldet.",
		"settings.admins_delete_btn":              "Konto löschen",
		"settings.admins_flash_created":           "Eltern-Konto wurde angelegt.",
		"settings.admins_flash_deleted":           "Eltern-Konto wurde gelöscht.",
		"settings.admins_err_user":                "Bitte einen Benutzernamen eingeben.",
		"settings.admins_err_exists":              "Dieser Benutzername ist bereits vergeben.",
		"settings.admins_err_len":                 "Passwort muss mindestens 8 Zeichen lang sein.",
		"settings.admins_err_match":               "Passwörter stimmen nicht überein.",
		"settings.admins_err_create":              "Konto konnte nicht angelegt werden.",
		"settings.admins_err_self":                "Das aktuell angemeldete Konto kann nicht gelöscht werden.",
		"settings.admins_err_last":                "Das letzte Eltern-Konto kann nicht gelöscht werden.",
		"settings.admins_err_notfound":            "Konto nicht gefunden.",
		"settings.admins_err_delete":              "Konto konnte nicht gelöscht werden.",
		"settings.admins_invite_heading":          "Per E-Mail einladen",
		"settings.admins_invite_desc":             "Erstellt ein Eltern-Konto und sendet einen Einladungslink, über den die eingeladene Person ihr eigenes Passwort setzt. Der Link ist 7 Tage gültig.",
		"settings.admins_invite_email":            "E-Mail-Adresse",
		"settings.admins_invite_email_ph":         "z. B. mama@example.com",
		"settings.admins_invite_submit":           "Einladung senden",
		"settings.admins_invite_disabled":         "E-Mail-Versand ist nicht konfiguriert; Einladungen per E-Mail sind deaktiviert.",
		"settings.admins_invite_flash_sent":       "Einladung wurde versendet.",
		"settings.admins_invite_err_email":        "Bitte eine gültige E-Mail-Adresse eingeben.",
		"settings.admins_invite_err_email_exists": "Diese E-Mail-Adresse wird bereits verwendet.",
		"settings.admins_invite_err_send":         "Einladung konnte nicht versendet werden.",
		"settings.api_heading":                    "API-Tokens (Home Assistant & Automationen)",
		"settings.api_desc":                       "Erzeuge einen separaten Bearer-Token für /api/v1/admin/profiles (z. B. für Home Assistant). Der Token wird nur einmal angezeigt.",
		"settings.api_new_notice":                 "Neuer API-Token für „%s“ (nur einmal sichtbar):",
		"settings.api_name_label":                 "Name des API-Tokens",
		"settings.api_name_ph":                    "z. B. Home Assistant",
		"settings.api_create_btn":                 "API-Token erzeugen",
		"settings.api_last_seen":                  "Letzter Zugriff: %s",
		"settings.api_revoke_confirm":             "API-Token wirklich widerrufen?",
		"settings.api_revoke_btn":                 "Widerrufen",
		"settings.api_empty":                      "Noch keine API-Tokens angelegt.",
		"settings.api_flash_created":              "API-Token erzeugt.",
		"settings.api_flash_revoked":              "API-Token widerrufen.",
		"settings.api_err_revoke":                 "API-Token konnte nicht widerrufen werden.",
		"settings.sys_heading":                    "Systeminfo",
		"settings.sys_tz":                         "Zeitzone",
		"settings.sys_ver":                        "Aktuelle Policy-Version",
		"settings.sys_sse":                        "Verbundene SSE-Clients",

		// Legal
		"legal.title":   "Rechtliches & Datenschutz",
		"legal.heading": "Lizenz, Datenschutz & Haftungsausschluss",
	},
	"en": {
		// Navigation & common
		"nav.dashboard":        "Overview",
		"nav.clients":          "Computers",
		"nav.settings":         "Settings",
		"nav.help":             "Guide & Help",
		"nav.menu":             "Menu",
		"nav.logout":           "Sign out",
		"menu.theme":           "Theme",
		"menu.language":        "Language",
		"help.title":           "Guide & Help",
		"help.heading":         "Guide & Quick Start",
		"footer.legal":         "License, Privacy & Disclaimer",
		"theme.auto":           "Auto",
		"theme.light":          "Light",
		"theme.dark":           "Dark",
		"theme.title":          "Switch theme (Auto / Light / Dark)",
		"pw.show":              "Show password",
		"pw.hide":              "Hide password",
		"common.back":          "← Back",
		"common.back_overview": "← Overview",
		"common.back_login":    "← Sign in",
		"common.save":          "Save",
		"common.copy":          "Copy token",
		"common.copied":        "Copied!",
		"common.remove":        "Remove",
		"common.never":         "never",
		"common.online":        "Online",
		"common.offline":       "Offline",

		// Weekdays
		"weekday.mon": "Monday",
		"weekday.tue": "Tuesday",
		"weekday.wed": "Wednesday",
		"weekday.thu": "Thursday",
		"weekday.fri": "Friday",
		"weekday.sat": "Saturday",
		"weekday.sun": "Sunday",

		// Short weekdays
		"weekday_short.mon": "Mon",
		"weekday_short.tue": "Tue",
		"weekday_short.wed": "Wed",
		"weekday_short.thu": "Thu",
		"weekday_short.fri": "Fri",
		"weekday_short.sat": "Sat",
		"weekday_short.sun": "Sun",

		// Setup & Login
		"setup.title":            "Initial Setup",
		"setup.heading":          "Set up ScreenTime",
		"setup.desc":             "Create the first parent account. This page will be permanently disabled afterwards.",
		"setup.username":         "Username",
		"setup.email":            "Email address (optional)",
		"setup.email_ph":         "e.g. parent@example.com",
		"setup.password":         "Password (at least 8 characters)",
		"setup.password_confirm": "Confirm password",
		"setup.submit":           "Create parent account",
		"setup.err_user":         "Please enter a username.",
		"setup.err_email":        "Please enter a valid email address.",
		"setup.err_pass_len":     "Password must be at least 8 characters long.",
		"setup.err_pass_match":   "Passwords do not match.",
		"setup.err_create":       "Could not create account.",
		"setup.flash_created":    "Parent account created.",

		"login.title":           "Sign in",
		"login.heading":         "ScreenTime Sign in",
		"login.username":        "Username",
		"login.password":        "Password",
		"login.submit":          "Sign in",
		"login.err_ratelimit":   "Too many failed attempts. Please try again in %s.",
		"login.err_invalid":     "Invalid username or password.",
		"login2fa.title":        "Two-factor login",
		"login2fa.heading":      "Two-factor login",
		"login2fa.desc":         "Enter the 6-digit code from your authenticator app or a recovery code.",
		"login2fa.code":         "Code",
		"login2fa.code_ph":      "123456 or recovery code",
		"login2fa.submit":       "Confirm",
		"login2fa.back":         "Back to login",
		"login2fa.err_invalid":  "Invalid code. Please try again.",
		"login.forgot":          "Forgot password?",
		"login.flash_loggedout": "Signed out successfully.",

		// Forgot password, invitation & password reset
		"forgot.title":         "Forgot password",
		"forgot.heading":       "Reset password",
		"forgot.desc":          "Enter the email address of your parent account. If an account with this address exists, we will send you a reset link.",
		"forgot.email":         "Email address",
		"forgot.email_ph":      "parent@example.com",
		"forgot.submit":        "Send reset link",
		"forgot.flash_sent":    "If an account with this email address exists, a reset link has been sent.",
		"forgot.err_invalid":   "Please enter a valid email address.",
		"forgot.err_ratelimit": "Too many requests. Please try again in %s.",
		"forgot.err_disabled":  "Email delivery is not configured on this instance.",
		"forgot.disabled":      "Email delivery is not configured on this instance. Contact the person running ScreenTime.",

		"invite.title":            "Invitation",
		"invite.heading":          "ScreenTime invitation",
		"invite.desc":             "You have been invited to set up a parent account. Choose your password now.",
		"invite.for_account":      "Account: %s (%s)",
		"invite.password":         "Password (at least 8 characters)",
		"invite.password_confirm": "Confirm password",
		"invite.submit":           "Set password & accept invitation",
		"invite.err_invalid":      "This invitation is invalid or has expired.",
		"invite.err_pass_len":     "Password must be at least 8 characters long.",
		"invite.err_pass_match":   "Passwords do not match.",
		"invite.err_save":         "Could not save password.",
		"invite.flash_done":       "Invitation accepted. You can now sign in.",

		"reset.title":            "Reset password",
		"reset.heading":          "Choose a new password",
		"reset.desc":             "Choose a new password for your parent account. All active sessions will be signed out.",
		"reset.password":         "New password (at least 8 characters)",
		"reset.password_confirm": "Confirm new password",
		"reset.submit":           "Save new password",
		"reset.request_new":      "Request a new link",
		"reset.err_invalid":      "This link is invalid or has expired. Request a new link.",
		"reset.err_pass_len":     "Password must be at least 8 characters long.",
		"reset.err_pass_match":   "Passwords do not match.",
		"reset.err_save":         "Could not save password.",
		"reset.flash_done":       "Password changed. You can now sign in.",

		"email.invite_subject": "Invitation to ScreenTime for %s",
		"email.invite_body":    "Hello,\n\nyou have been invited to set up a parent account on ScreenTime for the username “%s”.\n\nChoose your password using this link (valid for 7 days):\n%s\n\nIf you did not expect this invitation, you can ignore this email.\n",
		"email.reset_subject":  "Reset your ScreenTime password",
		"email.reset_body":     "Hello,\n\na password reset was requested for your ScreenTime account “%s”.\n\nChoose a new password using this link (valid for 1 hour):\n%s\n\nIf you did not request this, you can ignore this email; your password remains unchanged.\n",

		// Dashboard
		"dash.title":             "Overview",
		"dash.heading":           "Screen time today",
		"dash.as_of":             "As of %s",
		"dash.add_child":         "+ Add child",
		"dash.empty_title":       "No child profiles yet",
		"dash.empty_desc":        "Create a child profile with daily limits & allowed hours first, then add your first computer under Computers.",
		"dash.empty_cta":         "Create first profile",
		"dash.status.idle":       "Available",
		"dash.status.active":     "Active",
		"dash.status.locked":     "Locked",
		"dash.status.window":     "Outside hours",
		"dash.status.exhausted":  "Time up",
		"dash.sub.ready":         "Ready",
		"dash.sub.manual_lock":   "Manually locked",
		"dash.sub.day_blocked":   "Blocked today",
		"dash.sub.next_window":   "Next window at %s",
		"dash.sub.outside_win":   "Outside allowed hours",
		"dash.sub.daily_limit":   "Daily limit reached",
		"dash.sub.active_on":     "Active on %s",
		"dash.rem_unlimited":     "Unlimited",
		"dash.rem_zero":          "0m remaining",
		"dash.rem_value":         "%s remaining",
		"dash.used_label":        "Used: %s",
		"dash.limit_label":       "Limit: %s",
		"dash.bonus_unit":        "%+dm",
		"dash.no_daily_limit":    "Used today: %s · No daily limit",
		"dash.btn_plus15":        "+15m",
		"dash.btn_plus30":        "+30m",
		"dash.btn_minus15":       "-15m",
		"dash.btn_lock":          "Lock now",
		"dash.btn_unlock":        "Unlock",
		"dash.btn_schedule":      "Schedule",
		"dash.flash_bonus":       "Adjusted time by %+dm (push sent).",
		"dash.flash_locked":      "Instant lock active (push sent).",
		"dash.flash_unlocked":    "Lock removed (push sent).",
		"dash.err_bonus_invalid": "Invalid bonus time.",
		"dash.err_bonus_save":    "Could not save bonus time.",
		"dash.err_lock":          "Could not lock profile.",
		"dash.err_unlock":        "Could not unlock profile.",
		"dash.week_heading":      "Last 7 days",
		"dash.week_total":        "Total: %s",
		"dash.week_avg":          "Avg %s/day",
		"dash.week_empty":        "No usage recorded in the last 7 days",
		"dash.week_day_empty":    "No usage",
		"dash.week_limit_line":   "Limit %s",

		// Profile form
		"profile.title_new":        "New Profile",
		"profile.heading_new":      "New Child Profile",
		"profile.title_edit":       "Schedule %s",
		"profile.heading_edit":     "Schedule: %s",
		"profile.name":             "Child name",
		"profile.name_placeholder": "e.g. Lisa",
		"profile.grace":            "Grace period after lock (minutes before session terminates, 0 = immediate)",
		"profile.schedule_heading": "Weekly schedule",
		"profile.hint_limit_label": "Daily limit (min):",
		"profile.hint_limit":       "empty = unlimited, 0 = day blocked.",
		"profile.hint_win_label":   "Allowed windows:",
		"profile.hint_win":         "e.g. 15:00-19:30 or comma-separated 09:00-12:00, 15:00-20:00; empty = no restriction; - = day blocked.",
		"profile.col_day":          "Day",
		"profile.col_limit":        "Daily limit (min)",
		"profile.col_windows":      "Allowed windows",
		"profile.ph_unlimited":     "unlimited",
		"profile.ph_window":        "e.g. 15:00-19:30",
		"profile.mapped_heading":   "Assigned computers & Linux users",
		"profile.mapped_empty":     "No computer assigned yet. Manage user mappings under Computers.",
		"profile.manage_clients":   "Manage computers",
		"profile.delete_heading":   "Delete profile",
		"profile.delete_desc":      "Deletes this child profile along with its mappings and daily usage history.",
		"profile.delete_confirm":   "Really delete this profile?",
		"profile.delete_btn":       "Delete profile",
		"profile.flash_saved":      "Schedule saved.",
		"profile.flash_deleted":    "Profile deleted.",
		"profile.err_exists":       "A profile with this name/ID already exists.",
		"profile.err_delete":       "Could not delete profile.",

		// Clients
		"clients.title":            "Computers",
		"clients.heading":          "Child Computers (Clients)",
		"clients.new_token_title":  "New client token for “%s”",
		"clients.new_token_desc":   "This token is shown only once. Save it on the Linux client at /etc/screentime/token (mode 0600, owner _screentime).",
		"clients.add_heading":      "Add new computer",
		"clients.name_label":       "Computer name",
		"clients.name_placeholder": "e.g. Kids Laptop (CachyOS)",
		"clients.add_btn":          "Create computer & generate token",
		"clients.empty":            "No computers configured yet.",
		"clients.last_seen":        "Last seen: %s",
		"clients.mapped_users":     "Assigned Linux users:",
		"clients.mapped_none":      "No users assigned yet.",
		"clients.linux_user_label": "Linux username",
		"clients.linux_user_ph":    "e.g. lisa",
		"clients.profile_label":    "Child profile",
		"clients.map_btn":          "Assign",
		"clients.rotate_confirm":   "Generate a new token? The old token will become invalid immediately.",
		"clients.rotate_btn":       "Rotate token",
		"clients.delete_confirm":   "Really delete this computer?",
		"clients.delete_btn":       "Delete computer",
		"clients.flash_created":    "Computer created.",
		"clients.flash_rotated":    "New token generated (old token is immediately invalid).",
		"clients.flash_deleted":    "Computer deleted.",
		"clients.flash_mapped":     "User assigned.",
		"clients.flash_unmapped":   "Mapping removed.",
		"clients.err_rotate":       "Could not rotate token.",
		"clients.err_delete":       "Could not delete computer.",
		"clients.err_unmap":        "Could not remove mapping.",

		// Settings
		"settings.title":                          "Settings",
		"settings.heading":                        "Settings",
		"settings.pw_heading":                     "Change password (%s)",
		"settings.pw_desc":                        "Changing your password automatically signs out all other active sessions.",
		"settings.pw_current":                     "Current password",
		"settings.pw_new":                         "New password (at least 8 characters)",
		"settings.pw_confirm":                     "Confirm new password",
		"settings.pw_submit":                      "Save password",
		"settings.pw_err_wrong":                   "Current password is incorrect.",
		"settings.pw_err_len":                     "New password must be at least 8 characters long.",
		"settings.pw_err_match":                   "Passwords do not match.",
		"settings.pw_err_save":                    "Could not save password.",
		"settings.pw_flash_saved":                 "Password changed. Other sessions have been signed out.",
		"settings.email_heading":                  "Email address",
		"settings.email_desc":                     "With a stored email address you can reset your password by email. Changes require your current password.",
		"settings.email_current":                  "Current: %s",
		"settings.email_none":                     "No email address stored.",
		"settings.email_label":                    "New email address",
		"settings.email_ph":                       "parent@example.com",
		"settings.email_password":                 "Current password",
		"settings.email_submit":                   "Save email address",
		"settings.email_flash_saved":              "Email address saved.",
		"settings.email_err_invalid":              "Please enter a valid email address.",
		"settings.email_err_exists":               "This email address is already in use.",
		"settings.email_err_password":             "Current password is incorrect.",
		"settings.email_err_save":                 "Could not save email address.",
		"settings.totp_heading":                   "Two-factor authentication (TOTP)",
		"settings.totp_desc":                      "Add an authenticator app as a second factor for your parent account.",
		"settings.totp_status_enabled":            "2FA is enabled",
		"settings.totp_status_disabled":           "2FA is not enabled",
		"settings.totp_setup_btn":                 "Set up 2FA",
		"settings.totp_pending_desc":              "Scan the QR code with your authenticator app (e.g. Aegis, FreeOTP, Google Authenticator) or use the secret key/otpauth URL, then confirm with the 6-digit code.",
		"settings.totp_qr_hint":                   "Scan the QR code with your authenticator app",
		"settings.totp_secret_label":              "Secret key (Base32)",
		"settings.totp_uri_label":                 "otpauth URL",
		"settings.totp_code":                      "6-digit code",
		"settings.totp_code_or_recovery":          "6-digit code or recovery code",
		"settings.totp_enable_btn":                "Enable 2FA",
		"settings.totp_current_password":          "Current password",
		"settings.totp_disable_btn":               "Disable 2FA",
		"settings.totp_recovery_notice":           "Recovery codes – save these now!",
		"settings.totp_recovery_desc":             "These codes are shown only once. Each code can be used once to sign in if you lose access to your authenticator app.",
		"settings.totp_flash_setup":               "2FA setup started. Please confirm the code.",
		"settings.totp_flash_enabled":             "2FA enabled.",
		"settings.totp_flash_disabled":            "2FA disabled.",
		"settings.totp_err_enabled":               "2FA is already enabled.",
		"settings.totp_err_setup":                 "No pending 2FA setup found.",
		"settings.totp_err_code":                  "Invalid code.",
		"settings.totp_err_password":              "Current password is incorrect.",
		"settings.totp_err_save":                  "Could not save 2FA configuration.",
		"settings.admins_heading":                 "Parent accounts",
		"settings.admins_desc":                    "All parent accounts have the same permissions. At least one account must remain; the currently signed-in account cannot be deleted.",
		"settings.admins_created":                 "Created: %s",
		"settings.admins_you":                     "current account",
		"settings.admins_add_heading":             "Add another parent account",
		"settings.admins_pending":                 "Invitation pending",
		"settings.admins_username":                "Username",
		"settings.admins_username_ph":             "e.g. mum",
		"settings.admins_password":                "Password (at least 8 characters)",
		"settings.admins_password_confirm":        "Confirm password",
		"settings.admins_create_btn":              "Create parent account",
		"settings.admins_delete_confirm":          "Really delete this parent account? All active sessions of this account will be signed out.",
		"settings.admins_delete_btn":              "Delete account",
		"settings.admins_flash_created":           "Parent account created.",
		"settings.admins_flash_deleted":           "Parent account deleted.",
		"settings.admins_err_user":                "Please enter a username.",
		"settings.admins_err_exists":              "This username is already taken.",
		"settings.admins_err_len":                 "Password must be at least 8 characters long.",
		"settings.admins_err_match":               "Passwords do not match.",
		"settings.admins_err_create":              "Could not create account.",
		"settings.admins_err_self":                "The currently signed-in account cannot be deleted.",
		"settings.admins_err_last":                "The last parent account cannot be deleted.",
		"settings.admins_err_notfound":            "Account not found.",
		"settings.admins_err_delete":              "Could not delete account.",
		"settings.admins_invite_heading":          "Invite by email",
		"settings.admins_invite_desc":             "Creates a parent account and sends an invitation link so the invited person can choose their own password. The link is valid for 7 days.",
		"settings.admins_invite_email":            "Email address",
		"settings.admins_invite_email_ph":         "e.g. mum@example.com",
		"settings.admins_invite_submit":           "Send invitation",
		"settings.admins_invite_disabled":         "Email delivery is not configured; email invitations are disabled.",
		"settings.admins_invite_flash_sent":       "Invitation sent.",
		"settings.admins_invite_err_email":        "Please enter a valid email address.",
		"settings.admins_invite_err_email_exists": "This email address is already in use.",
		"settings.admins_invite_err_send":         "Could not send invitation.",
		"settings.api_heading":                    "API Tokens (Home Assistant & Automations)",
		"settings.api_desc":                       "Create a dedicated Bearer token for /api/v1/admin/profiles (e.g. for Home Assistant). The token is shown only once.",
		"settings.api_new_notice":                 "New API token for “%s” (shown only once):",
		"settings.api_name_label":                 "API token name",
		"settings.api_name_ph":                    "e.g. Home Assistant",
		"settings.api_create_btn":                 "Create API token",
		"settings.api_last_seen":                  "Last used: %s",
		"settings.api_revoke_confirm":             "Really revoke this API token?",
		"settings.api_revoke_btn":                 "Revoke",
		"settings.api_empty":                      "No API tokens created yet.",
		"settings.api_flash_created":              "API token created.",
		"settings.api_flash_revoked":              "API token revoked.",
		"settings.api_err_revoke":                 "Could not revoke API token.",
		"settings.sys_heading":                    "System info",
		"settings.sys_tz":                         "Timezone",
		"settings.sys_ver":                        "Current policy version",
		"settings.sys_sse":                        "Connected SSE clients",

		// Legal
		"legal.title":   "Legal & Privacy",
		"legal.heading": "License, Privacy Notice & Disclaimer",
	},
}
