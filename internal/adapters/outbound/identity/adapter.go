package identity

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/sigxcpu/nas/internal/domain"
)

// PasswordVerifier checks a username/password pair, returning nil on success.
type PasswordVerifier func(username, password string) error

type Adapter struct {
	mu              sync.RWMutex
	users           map[string]domain.User
	groups          map[string]domain.Group
	lockedOverrides map[string]bool
	verifyPassword  PasswordVerifier
	nextUID         int32
	nextGID         int32

	smbMu         sync.Mutex
	smbSalt       [32]byte
	smbSyncedHash map[string][32]byte
}

func NewAdapter() *Adapter {
	a := &Adapter{
		users:           make(map[string]domain.User),
		groups:          make(map[string]domain.Group),
		lockedOverrides: make(map[string]bool),
		smbSyncedHash:   make(map[string][32]byte),
		nextUID:         1000,
		nextGID:         1000,
		verifyPassword: func(username, password string) error {
			return AuthenticatePAM("", username, password)
		},
	}
	_, _ = rand.Read(a.smbSalt[:])
	a.loadFromLinuxSystem()
	a.loadSambaUsers()
	return a
}

// SetPasswordVerifier replaces the PAM password check (used by tests).
func (a *Adapter) SetPasswordVerifier(fn PasswordVerifier) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.verifyPassword = fn
}

func (a *Adapter) computeSmbDigest(username, password string) [32]byte {
	mac := hmac.New(sha256.New, a.smbSalt[:])
	_, _ = mac.Write([]byte(username))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(password))
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

func (a *Adapter) loadSambaUsers() {
	if _, err := exec.LookPath("pdbedit"); err != nil {
		return
	}
	out, err := exec.Command("pdbedit", "-L").Output()
	if err != nil {
		return
	}
	smbSet := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) > 0 && parts[0] != "" {
			smbSet[parts[0]] = true
		}
	}
	for username, u := range a.users {
		if smbSet[username] {
			u.SMBEnabled = true
			a.users[username] = u
		}
	}
}

func readShadowLockedUsers() map[string]bool {
	locked := make(map[string]bool)
	f, err := os.Open("/etc/shadow")
	if err != nil {
		return locked
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 2 {
			continue
		}
		pw := parts[1]
		if strings.HasPrefix(pw, "!$") || pw == "!" || pw == "!!" {
			locked[parts[0]] = true
		}
	}
	return locked
}

func (a *Adapter) loadFromLinuxSystem() {
	shadowLocked := readShadowLockedUsers()
	gidToName := make(map[int32]string)
	if f, err := os.Open("/etc/group"); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Split(line, ":")
			if len(parts) < 4 {
				continue
			}
			gid, err := strconv.Atoi(parts[2])
			if err != nil {
				continue
			}
			var members []string
			if parts[3] != "" {
				members = strings.Split(parts[3], ",")
			} else {
				members = []string{}
			}
			isSystemGroup := gid < 1000 || gid > 10000
			g := domain.Group{
				ID:          parts[0],
				GroupName:   parts[0],
				GID:         int32(gid),
				Members:     members,
				SystemGroup: isSystemGroup,
			}
			a.groups[g.ID] = g
			gidToName[int32(gid)] = g.GroupName
			if int32(gid) >= a.nextGID && gid <= 10000 {
				a.nextGID = int32(gid) + 1
			}
		}
	}

	if f, err := os.Open("/etc/passwd"); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Split(line, ":")
			if len(parts) < 7 {
				continue
			}
			uid, err1 := strconv.Atoi(parts[2])
			gid, err2 := strconv.Atoi(parts[3])
			if err1 != nil || err2 != nil {
				continue
			}
			username := parts[0]
			gecos := strings.Split(parts[4], ",")[0]
			homeDir := parts[5]
			shell := parts[6]
			isSystem := uid < 1000 || uid > 10000
			sshEnabled := !strings.HasSuffix(shell, "nologin") && !strings.HasSuffix(shell, "false")

			var suppGroups []string
			for _, grp := range a.groups {
				for _, m := range grp.Members {
					if m == username {
						suppGroups = append(suppGroups, grp.GroupName)
					}
				}
			}
			if suppGroups == nil {
				suppGroups = []string{}
			}

			isAdmin := uid == 0 ||
				containsStr(suppGroups, "wheel") ||
				containsStr(suppGroups, "sudo") ||
				containsStr(suppGroups, "adm") ||
				gidToName[int32(gid)] == "wheel" ||
				gidToName[int32(gid)] == "sudo"

			isLocked := shadowLocked[username]
			smbEnabled := false
			if prev, exists := a.users[username]; exists {
				smbEnabled = prev.SMBEnabled
			}
			if override, hasOverride := a.lockedOverrides[username]; hasOverride {
				isLocked = override
			}

			keys := readAuthorizedKeys(homeDir)
			u := domain.User{
				ID:                  username,
				Username:            username,
				UID:                 int32(uid),
				PrimaryGID:          int32(gid),
				PrimaryGroup:        gidToName[int32(gid)],
				SupplementaryGroups: suppGroups,
				FullName:            gecos,
				HomeDirectory:       homeDir,
				Shell:               shell,
				SSHEnabled:          sshEnabled,
				SSHPasswordAuth:     sshEnabled,
				SSHAuthorizedKeys:   keys,
				Locked:              isLocked,
				SystemAccount:       isSystem,
				IsAdmin:             isAdmin,
				SMBEnabled:          smbEnabled,
			}
			a.users[username] = u
			if int32(uid) >= a.nextUID && uid <= 10000 {
				a.nextUID = int32(uid) + 1
			}
		}
	}
}

func readAuthorizedKeys(homeDir string) []string {
	if homeDir == "" || homeDir == "/" || homeDir == "/nonexistent" {
		return []string{}
	}
	path := filepath.Join(homeDir, ".ssh", "authorized_keys")
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{}
	}
	var keys []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			keys = append(keys, line)
		}
	}
	if keys == nil {
		return []string{}
	}
	return keys
}

func (a *Adapter) Authenticate(ctx context.Context, username, password string) (*domain.User, error) {
	// Errors are deliberately identical for unknown users, wrong passwords and
	// locked accounts so the login endpoint cannot be used to enumerate users.
	invalid := fmt.Errorf("%w: invalid username or password", domain.ErrUnauthorized)
	if username == "" || password == "" {
		return nil, invalid
	}

	a.mu.RLock()
	verify := a.verifyPassword
	a.mu.RUnlock()
	if verify == nil || verify(username, password) != nil {
		return nil, invalid
	}

	a.mu.RLock()
	user, ok := a.users[username]
	a.mu.RUnlock()
	if !ok {
		// User might have been created via CLI (adduser/useradd) after daemon startup.
		a.mu.Lock()
		a.loadFromLinuxSystem()
		a.loadSambaUsers()
		user, ok = a.users[username]
		a.mu.Unlock()
	}
	if !ok || user.Locked {
		return nil, invalid
	}

	// Synchronize Samba password at most once per unique (username, password) digest
	// instead of spawning smbpasswd on every stateless HTTP Basic Auth request.
	if os.Geteuid() == 0 && password != "" {
		a.syncSambaUserOnce(username, password)
		a.mu.RLock()
		if updated, exists := a.users[username]; exists {
			user = updated
		}
		a.mu.RUnlock()
	}

	cp := user
	cp.Password = ""
	return &cp, nil
}

func (a *Adapter) syncSambaUserOnce(username, password string) {
	digest := a.computeSmbDigest(username, password)

	a.smbMu.Lock()
	defer a.smbMu.Unlock()

	if prev, ok := a.smbSyncedHash[username]; ok && hmac.Equal(prev[:], digest[:]) {
		return
	}
	if _, err := exec.LookPath("smbpasswd"); err != nil {
		return
	}
	cmd := exec.Command("smbpasswd", "-a", "-s", username)
	cmd.Stdin = strings.NewReader(fmt.Sprintf("%s\n%s\n", password, password))
	if err := cmd.Run(); err == nil {
		_ = exec.Command("smbpasswd", "-e", username).Run()
		a.smbSyncedHash[username] = digest
		a.mu.Lock()
		if u, exists := a.users[username]; exists {
			u.SMBEnabled = true
			a.users[username] = u
		}
		a.mu.Unlock()
	}
}

func (a *Adapter) clearSmbSyncDigest(username string) {
	a.smbMu.Lock()
	delete(a.smbSyncedHash, username)
	a.smbMu.Unlock()
}

func (a *Adapter) findNextAvailableUIDLocked() int32 {
	used := make(map[int32]bool, len(a.users))
	for _, u := range a.users {
		used[u.UID] = true
	}
	for uid := int32(1000); uid <= 10000; uid++ {
		if !used[uid] {
			return uid
		}
	}
	var maxUID int32 = 1000
	for uid := range used {
		if uid > maxUID && uid < 60000 {
			maxUID = uid
		}
	}
	return maxUID + 1
}

func (a *Adapter) findNextAvailableGIDLocked() int32 {
	used := make(map[int32]bool, len(a.groups))
	for _, g := range a.groups {
		used[g.GID] = true
	}
	for gid := int32(1000); gid <= 10000; gid++ {
		if !used[gid] {
			return gid
		}
	}
	var maxGID int32 = 1000
	for gid := range used {
		if gid > maxGID && gid < 60000 {
			maxGID = gid
		}
	}
	return maxGID + 1
}

func (a *Adapter) ListUsers(ctx context.Context, includeSystem bool) ([]domain.User, error) {
	a.mu.Lock()
	a.loadFromLinuxSystem()
	a.loadSambaUsers()
	a.mu.Unlock()

	a.mu.RLock()
	defer a.mu.RUnlock()
	var out []domain.User
	for _, u := range a.users {
		if !includeSystem && (u.UID < 1000 || u.UID > 10000 || u.SystemAccount) {
			continue
		}
		cp := u
		cp.Password = ""
		out = append(out, cp)
	}
	return out, nil
}

func (a *Adapter) GetUser(ctx context.Context, username string) (*domain.User, error) {
	a.mu.RLock()
	u, ok := a.users[username]
	a.mu.RUnlock()
	if !ok {
		a.mu.Lock()
		a.loadFromLinuxSystem()
		a.loadSambaUsers()
		u, ok = a.users[username]
		a.mu.Unlock()
	}
	if !ok {
		return nil, fmt.Errorf("%w: linux user %q", domain.ErrNotFound, username)
	}
	cp := u
	cp.Password = ""
	return &cp, nil
}

func (a *Adapter) CreateUser(ctx context.Context, user domain.User) (*domain.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.users[user.ID]; exists {
		return nil, fmt.Errorf("%w: linux user %q", domain.ErrAlreadyExists, user.ID)
	}

	if user.UID <= 0 {
		user.UID = a.findNextAvailableUIDLocked()
	} else {
		for _, existing := range a.users {
			if existing.UID == user.UID {
				return nil, fmt.Errorf("%w: UID %d is already in use by user %q", domain.ErrAlreadyExists, user.UID, existing.Username)
			}
		}
	}
	if user.PrimaryGroup == "" {
		user.PrimaryGroup = "users"
	}
	if grp, ok := a.groups[user.PrimaryGroup]; ok {
		user.PrimaryGID = grp.GID
	} else {
		user.PrimaryGID = 100
	}
	if user.SupplementaryGroups == nil {
		user.SupplementaryGroups = []string{}
	}
	if user.SSHAuthorizedKeys == nil {
		user.SSHAuthorizedKeys = []string{}
	}
	if user.Password != "" {
		if user.SMBPassword == "" {
			user.SMBPassword = user.Password
			user.SMBEnabled = true
		}
	}

	if os.Geteuid() == 0 {
		args := []string{"-m", "-d", user.HomeDirectory, "-s", user.Shell}
		if user.FullName != "" {
			args = append(args, "-c", user.FullName)
		}
		if len(user.SupplementaryGroups) > 0 {
			args = append(args, "-G", strings.Join(user.SupplementaryGroups, ","))
		}
		args = append(args, user.ID)
		_ = exec.CommandContext(ctx, "useradd", args...).Run()
		if user.Password != "" {
			cmd := exec.CommandContext(ctx, "chpasswd")
			cmd.Stdin = strings.NewReader(fmt.Sprintf("%s:%s", user.ID, user.Password))
			_ = cmd.Run()
		}
		if user.Locked {
			_ = exec.CommandContext(ctx, "usermod", "-L", user.ID).Run()
		}
		if len(user.SSHAuthorizedKeys) > 0 {
			writeAuthorizedKeys(user.HomeDirectory, user.SSHAuthorizedKeys)
		}
		if user.SMBPassword != "" {
			cmd := exec.CommandContext(ctx, "smbpasswd", "-a", "-s", user.ID)
			cmd.Stdin = strings.NewReader(fmt.Sprintf("%s\n%s\n", user.SMBPassword, user.SMBPassword))
			_ = cmd.Run()
			if !user.SMBEnabled {
				_ = exec.CommandContext(ctx, "smbpasswd", "-d", user.ID).Run()
			}
		}
	}
	if user.SMBPassword != "" && user.SMBEnabled {
		a.smbMu.Lock()
		a.smbSyncedHash[user.ID] = a.computeSmbDigest(user.ID, user.SMBPassword)
		a.smbMu.Unlock()
	} else if user.SMBPassword != "" {
		user.SMBEnabled = true
	}

	a.lockedOverrides[user.ID] = user.Locked
	user.Password = ""
	user.SMBPassword = ""
	a.users[user.ID] = user
	cp := user
	return &cp, nil
}

func (a *Adapter) UpdateUser(ctx context.Context, user domain.User, fields []string) (*domain.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	existing, ok := a.users[user.ID]
	if !ok {
		return nil, fmt.Errorf("%w: linux user %q", domain.ErrNotFound, user.ID)
	}

	applyAll := len(fields) == 0
	hasField := func(names ...string) bool {
		if applyAll {
			return true
		}
		for _, f := range fields {
			for _, name := range names {
				if f == name {
					return true
				}
			}
		}
		return false
	}

	prevLocked := existing.Locked
	prevShell := existing.Shell

	if hasField("uid") && user.UID > 0 && user.UID != existing.UID {
		for _, other := range a.users {
			if other.ID != user.ID && other.UID == user.UID {
				return nil, fmt.Errorf("%w: UID %d is already in use by user %q", domain.ErrAlreadyExists, user.UID, other.Username)
			}
		}
		existing.UID = user.UID
	}

	if hasField("full_name", "fullName") && (!applyAll || user.FullName != "") {
		existing.FullName = user.FullName
	}
	if hasField("home_directory", "homeDirectory") && (!applyAll || user.HomeDirectory != "") {
		existing.HomeDirectory = user.HomeDirectory
	}
	if hasField("shell") && (!applyAll || user.Shell != "") {
		existing.Shell = user.Shell
	}
	if hasField("primary_group", "primaryGroup") && (!applyAll || user.PrimaryGroup != "") {
		existing.PrimaryGroup = user.PrimaryGroup
	}
	if hasField("supplementary_groups", "supplementaryGroups") && (!applyAll || user.SupplementaryGroups != nil) {
		existing.SupplementaryGroups = user.SupplementaryGroups
	}
	if hasField("ssh_enabled", "sshEnabled") {
		existing.SSHEnabled = user.SSHEnabled
		if !existing.SSHEnabled && !hasField("shell") {
			existing.Shell = "/usr/sbin/nologin"
		}
	}
	if hasField("ssh_password_auth", "sshPasswordAuth") {
		existing.SSHPasswordAuth = user.SSHPasswordAuth
	}
	if hasField("ssh_authorized_keys", "sshAuthorizedKeys") && (!applyAll || user.SSHAuthorizedKeys != nil) {
		existing.SSHAuthorizedKeys = user.SSHAuthorizedKeys
	}
	if hasField("locked") {
		existing.Locked = user.Locked
		a.lockedOverrides[user.ID] = user.Locked
	}
	if hasField("is_admin", "isAdmin") {
		existing.IsAdmin = user.IsAdmin
	}

	if os.Geteuid() == 0 {
		if existing.Shell != "" && existing.Shell != prevShell {
			_ = exec.CommandContext(ctx, "usermod", "-s", existing.Shell, user.ID).Run()
		}
		if existing.Locked != prevLocked {
			if existing.Locked {
				_ = exec.CommandContext(ctx, "usermod", "-L", user.ID).Run()
			} else {
				_ = exec.CommandContext(ctx, "usermod", "-U", user.ID).Run()
			}
		}
	}

	if user.Password != "" {
		if user.SMBPassword == "" {
			user.SMBPassword = user.Password
		}
		a.clearSmbSyncDigest(user.ID)
		if os.Geteuid() == 0 {
			cmd := exec.CommandContext(ctx, "chpasswd")
			cmd.Stdin = strings.NewReader(fmt.Sprintf("%s:%s", user.ID, user.Password))
			_ = cmd.Run()
		}
	}
	if user.SMBPassword != "" {
		existing.SMBEnabled = true
		a.clearSmbSyncDigest(user.ID)
		if os.Geteuid() == 0 {
			cmd := exec.CommandContext(ctx, "smbpasswd", "-a", "-s", user.ID)
			cmd.Stdin = strings.NewReader(fmt.Sprintf("%s\n%s\n", user.SMBPassword, user.SMBPassword))
			if err := cmd.Run(); err == nil {
				a.smbMu.Lock()
				a.smbSyncedHash[user.ID] = a.computeSmbDigest(user.ID, user.SMBPassword)
				a.smbMu.Unlock()
			}
		}
	}
	if hasField("smb_enabled", "smbEnabled") && user.SMBEnabled != existing.SMBEnabled {
		existing.SMBEnabled = user.SMBEnabled
		a.clearSmbSyncDigest(user.ID)
		if os.Geteuid() == 0 {
			if existing.SMBEnabled {
				_ = exec.CommandContext(ctx, "smbpasswd", "-e", user.ID).Run()
			} else {
				_ = exec.CommandContext(ctx, "smbpasswd", "-d", user.ID).Run()
			}
		}
	}
	if os.Geteuid() == 0 && len(existing.SSHAuthorizedKeys) > 0 {
		writeAuthorizedKeys(existing.HomeDirectory, existing.SSHAuthorizedKeys)
	}
	a.users[user.ID] = existing
	cp := existing
	return &cp, nil
}

func (a *Adapter) DeleteUser(ctx context.Context, username string, removeHome bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.users[username]; !exists {
		return fmt.Errorf("%w: linux user %q", domain.ErrNotFound, username)
	}
	if os.Geteuid() == 0 {
		_ = exec.CommandContext(ctx, "smbpasswd", "-x", username).Run()
		args := []string{}
		if removeHome {
			args = append(args, "-r")
		}
		args = append(args, username)
		_ = exec.CommandContext(ctx, "userdel", args...).Run()
	}
	a.clearSmbSyncDigest(username)
	delete(a.lockedOverrides, username)
	delete(a.users, username)
	return nil
}

func (a *Adapter) ListGroups(ctx context.Context, includeSystem bool) ([]domain.Group, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var out []domain.Group
	for _, g := range a.groups {
		if !includeSystem && (g.GID < 1000 || g.GID > 10000 || g.SystemGroup) {
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

func (a *Adapter) GetGroup(ctx context.Context, groupName string) (*domain.Group, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	g, ok := a.groups[groupName]
	if !ok {
		return nil, fmt.Errorf("%w: linux group %q", domain.ErrNotFound, groupName)
	}
	cp := g
	return &cp, nil
}

func (a *Adapter) CreateGroup(ctx context.Context, group domain.Group) (*domain.Group, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.groups[group.ID]; exists {
		return nil, fmt.Errorf("%w: linux group %q", domain.ErrAlreadyExists, group.ID)
	}

	if group.GID <= 0 {
		group.GID = a.findNextAvailableGIDLocked()
	} else {
		for _, existing := range a.groups {
			if existing.GID == group.GID {
				return nil, fmt.Errorf("%w: GID %d is already in use by group %q", domain.ErrAlreadyExists, group.GID, existing.GroupName)
			}
		}
	}

	if group.Members == nil {
		group.Members = []string{}
	}
	if os.Geteuid() == 0 {
		_ = exec.CommandContext(ctx, "groupadd", "-g", strconv.Itoa(int(group.GID)), group.ID).Run()
	}
	a.groups[group.ID] = group
	cp := group
	return &cp, nil
}

func (a *Adapter) UpdateGroup(ctx context.Context, group domain.Group, fields []string) (*domain.Group, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	existing, ok := a.groups[group.ID]
	if !ok {
		return nil, fmt.Errorf("%w: linux group %q", domain.ErrNotFound, group.ID)
	}

	if group.GID > 0 && group.GID != existing.GID {
		for _, other := range a.groups {
			if other.ID != group.ID && other.GID == group.GID {
				return nil, fmt.Errorf("%w: GID %d is already in use by group %q", domain.ErrAlreadyExists, group.GID, other.GroupName)
			}
		}
		existing.GID = group.GID
	}

	if group.Members != nil {
		existing.Members = group.Members
	}
	a.groups[group.ID] = existing
	cp := existing
	return &cp, nil
}

func (a *Adapter) DeleteGroup(ctx context.Context, groupName string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.groups[groupName]; !exists {
		return fmt.Errorf("%w: linux group %q", domain.ErrNotFound, groupName)
	}
	if os.Geteuid() == 0 {
		_ = exec.CommandContext(ctx, "groupdel", groupName).Run()
	}
	delete(a.groups, groupName)
	return nil
}

func writeAuthorizedKeys(homeDir string, keys []string) {
	sshDir := filepath.Join(homeDir, ".ssh")
	_ = os.MkdirAll(sshDir, 0o700)
	content := strings.Join(keys, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(sshDir, "authorized_keys"), []byte(content), 0o600)
}

func containsStr(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
