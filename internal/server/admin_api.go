package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/stesind/screentime/internal/policy"
)

// AdminDayHistory holds one day's total and per-computer usage (in minutes) for Home Assistant charts.
type AdminDayHistory struct {
	Date     string         `json:"date"`
	Weekday  string         `json:"weekday"`
	TotalMin int            `json:"total_min"`
	ByClient map[string]int `json:"by_client"`
}

// AdminProfileStatus is the Home-Assistant-friendly JSON representation of one child profile.
type AdminProfileStatus struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Allowed         bool              `json:"allowed"`
	Status          string            `json:"status"` // "active", "idle", "locked", "outside_window", "limit_reached", "day_blocked"
	Reason          string            `json:"reason"`
	ManuallyLocked  bool              `json:"manually_locked"`
	LockedUntil     *time.Time        `json:"locked_until"`
	Active          bool              `json:"active"`
	ActiveClients   []string          `json:"active_clients"`
	OnlineClients   []string          `json:"online_clients"`
	UsedSec         int               `json:"used_sec"`
	UsedMin         int               `json:"used_min"`
	DailyLimitSec   int               `json:"daily_limit_sec"` // -1 = unlimited
	DailyLimitMin   int               `json:"daily_limit_min"` // -1 = unlimited
	BonusMinToday   int               `json:"bonus_min_today"`
	RemainingSec    int               `json:"remaining_sec"` // -1 = unlimited
	RemainingMin    int               `json:"remaining_min"` // -1 = unlimited
	NextWindowStart string            `json:"next_window_start"`
	WeekTotalMin    int               `json:"week_total_min"`
	WeekAvgMin      int               `json:"week_avg_min"`
	History7d       []AdminDayHistory `json:"history_7d"`
}

// AdminProfilesResponse is returned by GET /api/v1/admin/profiles.
type AdminProfilesResponse struct {
	Date          string                        `json:"date"`
	ServerTime    time.Time                     `json:"server_time"`
	PolicyVersion int64                         `json:"policy_version"`
	Profiles      map[string]AdminProfileStatus `json:"profiles"`
}

func (s *Server) authenticateAdminAPI(r *http.Request) (*APIToken, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(auth, "Bearer ") {
		return nil, false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	if raw == "" {
		return nil, false
	}
	tok, err := s.store.AuthenticateAPIToken(raw, s.now())
	if err != nil {
		return nil, false
	}
	return tok, true
}

func toAdminProfileStatus(st ProfileDashboardState, series []DayUsageSummary, loc *time.Location, now time.Time) AdminProfileStatus {
	dec := st.Decision
	manualLocked := st.Profile.LockedUntil != nil && now.Before(*st.Profile.LockedUntil)

	status := "idle"
	if !dec.Allowed {
		switch dec.Reason {
		case policy.ReasonManualLock:
			status = "locked"
		case policy.ReasonOutsideWindow:
			status = "outside_window"
		case policy.ReasonDailyLimit:
			status = "limit_reached"
		case policy.ReasonDayBlocked:
			status = "day_blocked"
		default:
			status = "locked"
		}
	} else if len(st.ActiveClients) > 0 {
		status = "active"
	}

	var lockedUntil *time.Time
	if manualLocked && st.Profile.LockedUntil != nil {
		t := st.Profile.LockedUntil.In(loc)
		lockedUntil = &t
	}

	activeClients := st.ActiveClients
	if activeClients == nil {
		activeClients = []string{}
	}
	onlineClients := st.OnlineClients
	if onlineClients == nil {
		onlineClients = []string{}
	}

	limitMin := -1
	if dec.DailyLimitSec >= 0 {
		limitMin = dec.DailyLimitSec / 60
	}
	remMin := -1
	if dec.RemainingSec >= 0 {
		remMin = (dec.RemainingSec + 59) / 60
		if dec.RemainingSec == 0 {
			remMin = 0
		}
	}

	history := make([]AdminDayHistory, 0, len(series))
	weekTotalSec := 0
	for _, d := range series {
		weekTotalSec += d.TotalSec
		byClient := make(map[string]int, len(d.Clients))
		for _, cu := range d.Clients {
			byClient[cu.ClientName] += (cu.UsedSec + 59) / 60
		}
		totalMin := 0
		if d.TotalSec > 0 {
			totalMin = (d.TotalSec + 59) / 60
		}
		history = append(history, AdminDayHistory{
			Date:     d.Date,
			Weekday:  policy.WeekdayKey(d.Time.Weekday()),
			TotalMin: totalMin,
			ByClient: byClient,
		})
	}
	weekTotalMin := 0
	weekAvgMin := 0
	if weekTotalSec > 0 {
		weekTotalMin = (weekTotalSec + 59) / 60
		if len(series) > 0 {
			weekAvgMin = ((weekTotalSec / len(series)) + 59) / 60
		}
	}

	return AdminProfileStatus{
		ID:              st.Profile.ID,
		Name:            st.Profile.Name,
		Allowed:         dec.Allowed,
		Status:          status,
		Reason:          string(dec.Reason),
		ManuallyLocked:  manualLocked,
		LockedUntil:     lockedUntil,
		Active:          len(activeClients) > 0,
		ActiveClients:   activeClients,
		OnlineClients:   onlineClients,
		UsedSec:         st.TotalUsedSec,
		UsedMin:         st.TotalUsedSec / 60,
		DailyLimitSec:   dec.DailyLimitSec,
		DailyLimitMin:   limitMin,
		BonusMinToday:   st.BonusMinToday,
		RemainingSec:    dec.RemainingSec,
		RemainingMin:    remMin,
		NextWindowStart: dec.NextWindowStart,
		WeekTotalMin:    weekTotalMin,
		WeekAvgMin:      weekAvgMin,
		History7d:       history,
	}
}

func (s *Server) handleAdminProfilesList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateAdminAPI(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	now := s.now().In(s.loc)
	states, err := s.store.GetDashboardStates(s.loc, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	weekly, _, _ := s.store.GetRecentUsageByProfile(s.loc, now, 7)
	ver, _ := s.store.PolicyVersion()
	profiles := make(map[string]AdminProfileStatus, len(states))
	for _, st := range states {
		profiles[st.Profile.ID] = toAdminProfileStatus(st, weekly[st.Profile.ID], s.loc, now)
	}
	writeJSON(w, http.StatusOK, AdminProfilesResponse{
		Date:          now.Format("2006-01-02"),
		ServerTime:    now,
		PolicyVersion: ver,
		Profiles:      profiles,
	})
}

func (s *Server) getSingleAdminProfileStatus(id string, now time.Time) (AdminProfileStatus, bool, error) {
	states, err := s.store.GetDashboardStates(s.loc, now)
	if err != nil {
		return AdminProfileStatus{}, false, err
	}
	weekly, _, _ := s.store.GetRecentUsageByProfile(s.loc, now, 7)
	for _, st := range states {
		if st.Profile.ID == id {
			return toAdminProfileStatus(st, weekly[st.Profile.ID], s.loc, now), true, nil
		}
	}
	return AdminProfileStatus{}, false, nil
}

func (s *Server) handleAdminProfileGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateAdminAPI(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	id := r.PathValue("id")
	st, found, err := s.getSingleAdminProfileStatus(id, s.now().In(s.loc))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type adminBonusRequest struct {
	DeltaMin *int `json:"delta_min"`
	SetMin   *int `json:"set_min"`
}

func (s *Server) handleAdminProfileBonus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateAdminAPI(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	id := r.PathValue("id")
	var req adminBonusRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if (req.DeltaMin == nil && req.SetMin == nil) || (req.DeltaMin != nil && req.SetMin != nil) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "specify exactly one of delta_min or set_min"})
		return
	}

	now := s.now().In(s.loc)
	today := now.Format("2006-01-02")

	var ver int64
	var err error
	if req.DeltaMin != nil {
		if *req.DeltaMin < -1440 || *req.DeltaMin > 1440 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "delta_min out of range"})
			return
		}
		_, ver, err = s.store.AdjustBonus(id, today, *req.DeltaMin)
	} else {
		if *req.SetMin < -1440 || *req.SetMin > 1440 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "set_min out of range"})
			return
		}
		_, ver, err = s.store.SetBonus(id, today, *req.SetMin)
	}
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	s.broker.NotifyPolicyChanged(ver)

	st, _, err := s.getSingleAdminProfileStatus(id, now)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "policy_version": ver})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type adminLockRequest struct {
	Minutes int `json:"minutes"`
}

func (s *Server) handleAdminProfileLock(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateAdminAPI(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	id := r.PathValue("id")
	var req adminLockRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
	}

	now := s.now().In(s.loc)
	var until time.Time
	if req.Minutes > 0 {
		if req.Minutes > 24*60 {
			req.Minutes = 24 * 60
		}
		until = now.Add(time.Duration(req.Minutes) * time.Minute)
	} else {
		until = time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, s.loc)
	}

	ver, err := s.store.SetProfileLock(id, &until)
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	s.broker.NotifyPolicyChanged(ver)

	st, _, err := s.getSingleAdminProfileStatus(id, now)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "policy_version": ver})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminProfileUnlock(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateAdminAPI(r); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	id := r.PathValue("id")
	ver, err := s.store.SetProfileLock(id, nil)
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	s.broker.NotifyPolicyChanged(ver)

	st, _, err := s.getSingleAdminProfileStatus(id, s.now().In(s.loc))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "policy_version": ver})
		return
	}
	writeJSON(w, http.StatusOK, st)
}
