package agent

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"os/user"
	"strconv"
	"strings"
)

// ProtectedGroups lists Linux groups whose members must NEVER be locked or managed (ADR 0003).
var ProtectedGroups = map[string]bool{
	"sudo":  true,
	"wheel": true,
	"admin": true,
}

const MinManagedUID = 1000

// UserInfo holds resolved OS user identity and group names.
type UserInfo struct {
	Username string
	UID      int
	Groups   []string
}

// UserResolver resolves local OS users and their group memberships.
type UserResolver interface {
	Lookup(username string) (UserInfo, error)
}

// OSUserResolver uses Go's os/user plus /etc/group parsing so it works reliably
// with CGO_ENABLED=0 across Arch Linux, CachyOS, and Ubuntu.
type OSUserResolver struct {
	GroupFilePath string
}

// NewOSUserResolver returns the default OS user resolver.
func NewOSUserResolver() *OSUserResolver {
	return &OSUserResolver{GroupFilePath: "/etc/group"}
}

func (r *OSUserResolver) Lookup(username string) (UserInfo, error) {
	u, err := user.Lookup(username)
	if err != nil {
		return UserInfo{}, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return UserInfo{}, fmt.Errorf("parse uid %q: %w", u.Uid, err)
	}

	groupSet := map[string]bool{}
	if pg, err := user.LookupGroupId(u.Gid); err == nil && pg.Name != "" {
		groupSet[pg.Name] = true
	}
	if gids, err := u.GroupIds(); err == nil {
		for _, gid := range gids {
			if g, err := user.LookupGroupId(gid); err == nil && g.Name != "" {
				groupSet[g.Name] = true
			}
		}
	}

	// Defense in depth: also parse /etc/group directly in case pure-Go GroupIds misses anything.
	for _, gname := range groupsFromEtcGroup(r.GroupFilePath, username, u.Gid) {
		groupSet[gname] = true
	}

	groups := make([]string, 0, len(groupSet))
	for g := range groupSet {
		groups = append(groups, g)
	}
	return UserInfo{
		Username: username,
		UID:      uid,
		Groups:   groups,
	}, nil
}

func groupsFromEtcGroup(path, username, primaryGID string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 4 {
			continue
		}
		gname := parts[0]
		gid := parts[2]
		members := parts[3]
		if gid == primaryGID {
			out = append(out, gname)
			continue
		}
		if members == "" {
			continue
		}
		for _, m := range strings.Split(members, ",") {
			if strings.TrimSpace(m) == username {
				out = append(out, gname)
				break
			}
		}
	}
	return out
}

// SafetyGuard enforces ADR 0003's three-layer protection for system and sudo/admin users.
type SafetyGuard struct {
	managed  map[string]bool
	resolver UserResolver
	logger   *log.Logger
	warned   map[string]bool
}

// NewSafetyGuard constructs a SafetyGuard with an explicit opt-in managed_users list.
func NewSafetyGuard(managedUsers []string, resolver UserResolver, logger *log.Logger) *SafetyGuard {
	m := make(map[string]bool, len(managedUsers))
	for _, u := range managedUsers {
		u = strings.TrimSpace(u)
		if u != "" {
			m[u] = true
		}
	}
	return &SafetyGuard{
		managed:  m,
		resolver: resolver,
		logger:   logger,
		warned:   map[string]bool{},
	}
}

// CheckManaged returns (UserInfo, true) ONLY if username is:
//  1. explicitly present in local managed_users opt-in list,
//  2. has UID >= 1000 (not root or system account), and
//  3. is NOT a member of sudo, wheel, or admin.
func (g *SafetyGuard) CheckManaged(username string) (UserInfo, bool) {
	if !g.managed[username] {
		return UserInfo{}, false
	}
	info, err := g.resolver.Lookup(username)
	if err != nil {
		g.warnOnce("lookup:"+username, "Benutzer %q aus managed_users konnte nicht aufgelöst werden: %v", username, err)
		return UserInfo{}, false
	}
	if info.UID < MinManagedUID {
		g.warnOnce("uid:"+username, "SCHUTZ: Benutzer %q (UID %d < %d) wird niemals verwaltet oder gesperrt!", username, info.UID, MinManagedUID)
		return UserInfo{}, false
	}
	for _, grp := range info.Groups {
		if ProtectedGroups[grp] {
			g.warnOnce("grp:"+username, "SCHUTZ: Benutzer %q ist Mitglied der Admin-Gruppe %q und wird niemals verwaltet oder gesperrt!", username, grp)
			return UserInfo{}, false
		}
	}
	return info, true
}

// ManagedUsersList returns all currently valid, non-protected users from the opt-in list.
func (g *SafetyGuard) ManagedUsersList() []UserInfo {
	out := make([]UserInfo, 0, len(g.managed))
	for username := range g.managed {
		if info, ok := g.CheckManaged(username); ok {
			out = append(out, info)
		}
	}
	return out
}

func (g *SafetyGuard) warnOnce(key, format string, args ...any) {
	if g.logger == nil || g.warned[key] {
		return
	}
	g.warned[key] = true
	g.logger.Printf(format, args...)
}
