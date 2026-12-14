package share

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	osuser "os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sigxcpu/nas/internal/domain"
	"golang.org/x/net/webdav"
)

const (
	webdavMaxAuthFailures = 5
	webdavAuthWindow      = 5 * time.Minute
	webdavAuthBlockTime   = 1 * time.Minute
	webdavMaxAuthBuckets  = 4096

	allowWebdavReadOnly  = "OPTIONS, GET, HEAD, PROPFIND"
	allowWebdavReadWrite = "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, PROPFIND, PROPPATCH, COPY, MOVE, LOCK, UNLOCK"
)

type webdavAuthAttempt struct {
	failures     int
	windowStart  time.Time
	blockedUntil time.Time
}

type webdavUserKey struct{}

func withWebdavUser(ctx context.Context, u *domain.User) context.Context {
	if u == nil {
		return ctx
	}
	return context.WithValue(ctx, webdavUserKey{}, u)
}

func webdavUserFromContext(ctx context.Context) *domain.User {
	u, _ := ctx.Value(webdavUserKey{}).(*domain.User)
	return u
}

func resolveCallerGIDs(user *domain.User) map[uint32]bool {
	if user == nil || user.UID <= 0 || user.Username == "root" {
		return nil
	}
	gids := make(map[uint32]bool)
	if user.PrimaryGID >= 0 {
		gids[uint32(user.PrimaryGID)] = true
	}
	addGroupByName := func(name string) {
		name = strings.TrimPrefix(strings.TrimSpace(name), "@")
		if name == "" {
			return
		}
		if grp, err := osuser.LookupGroup(name); err == nil && grp != nil {
			if gid64, pErr := strconv.ParseUint(grp.Gid, 10, 32); pErr == nil {
				gids[uint32(gid64)] = true
			}
		}
	}
	addGroupByName(user.PrimaryGroup)
	for _, sg := range user.SupplementaryGroups {
		addGroupByName(sg)
	}
	return gids
}

// checkPosixAccess verifies Unix DAC mode bits (4=read, 2=write, 1=exec) for non-root callers.
func checkPosixAccess(fi os.FileInfo, user *domain.User, gids map[uint32]bool, wantBits os.FileMode) error {
	if user == nil || user.UID <= 0 || user.Username == "root" || fi == nil {
		return nil
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return nil
	}
	perm := fi.Mode().Perm()
	var effective os.FileMode
	switch {
	case st.Uid == uint32(user.UID):
		effective = (perm >> 6) & 7
	case gids[st.Gid]:
		effective = (perm >> 3) & 7
	default:
		effective = perm & 7
	}
	if effective&wantBits != wantBits {
		return os.ErrPermission
	}
	return nil
}

func checkStickyBitModify(parentInfo, targetInfo os.FileInfo, user *domain.User) error {
	if user == nil || user.UID <= 0 || user.Username == "root" || parentInfo == nil || targetInfo == nil {
		return nil
	}
	if parentInfo.Mode()&os.ModeSticky == 0 {
		return nil
	}
	parentSt, ok1 := parentInfo.Sys().(*syscall.Stat_t)
	targetSt, ok2 := targetInfo.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 || parentSt == nil || targetSt == nil {
		return nil
	}
	uid := uint32(user.UID)
	if targetSt.Uid != uid && parentSt.Uid != uid {
		return os.ErrPermission
	}
	return nil
}

func targetCreateGID(parentInfo os.FileInfo, user *domain.User) int {
	if user == nil {
		return -1
	}
	gid := int(user.PrimaryGID)
	if parentInfo != nil && parentInfo.Mode()&os.ModeSetgid != 0 {
		if st, ok := parentInfo.Sys().(*syscall.Stat_t); ok && st != nil {
			gid = int(st.Gid)
		}
	}
	return gid
}

// confinedWebdavDir implements webdav.FileSystem backed by os.Root so symlinks
// inside a share directory can never resolve outside baseDir, and enforces the
// authenticated WebDAV caller's Unix permissions.
type confinedWebdavDir struct {
	baseDir string
}

func cleanWebdavRelPath(name string) (string, error) {
	if strings.ContainsRune(name, '\x00') || (filepath.Separator != '/' && strings.ContainsRune(name, filepath.Separator)) {
		return "", os.ErrNotExist
	}
	clean := path.Clean("/" + name)
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" {
		rel = "."
	}
	return filepath.FromSlash(rel), nil
}

func (d confinedWebdavDir) checkTraverseAndParent(root *os.Root, rel string, user *domain.User, gids map[uint32]bool) (os.FileInfo, error) {
	baseInfo, err := os.Stat(d.baseDir)
	if err != nil {
		return nil, err
	}
	if err := checkPosixAccess(baseInfo, user, gids, 1); err != nil {
		return nil, err
	}
	if rel == "." {
		return baseInfo, nil
	}

	slashRel := filepath.ToSlash(rel)
	parts := strings.Split(slashRel, "/")
	parentInfo := baseInfo
	if len(parts) > 1 {
		var cur string
		for i := 0; i < len(parts)-1; i++ {
			if cur == "" {
				cur = parts[i]
			} else {
				cur = cur + "/" + parts[i]
			}
			fi, sErr := root.Stat(filepath.FromSlash(cur))
			if sErr != nil {
				return nil, sErr
			}
			if err := checkPosixAccess(fi, user, gids, 1); err != nil {
				return nil, err
			}
			parentInfo = fi
		}
	}
	return parentInfo, nil
}

func (d confinedWebdavDir) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	rel, err := cleanWebdavRelPath(name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(d.baseDir)
	if err != nil {
		return err
	}
	defer root.Close()

	user := webdavUserFromContext(ctx)
	gids := resolveCallerGIDs(user)
	parentInfo, err := d.checkTraverseAndParent(root, rel, user, gids)
	if err != nil {
		return err
	}
	if err := checkPosixAccess(parentInfo, user, gids, 3); err != nil {
		return err
	}

	if err := root.Mkdir(rel, perm); err != nil {
		return err
	}
	if os.Geteuid() == 0 && user != nil && user.UID > 0 {
		if df, oErr := root.Open(rel); oErr == nil {
			_ = df.Chown(int(user.UID), targetCreateGID(parentInfo, user))
			_ = df.Close()
		}
	}
	return nil
}

func (d confinedWebdavDir) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	rel, err := cleanWebdavRelPath(name)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.baseDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	user := webdavUserFromContext(ctx)
	gids := resolveCallerGIDs(user)
	parentInfo, err := d.checkTraverseAndParent(root, rel, user, gids)
	if err != nil {
		return nil, err
	}

	accMode := flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR)
	needRead := accMode == os.O_RDONLY || accMode == os.O_RDWR
	needWrite := accMode == os.O_WRONLY || accMode == os.O_RDWR || (flag&(os.O_TRUNC|os.O_APPEND)) != 0

	existingInfo, statErr := root.Stat(rel)
	creatingNew := false
	if statErr == nil {
		var bits os.FileMode
		if needRead {
			bits |= 4
		}
		if needWrite {
			bits |= 2
		}
		if existingInfo.IsDir() && needRead {
			bits |= 1
		}
		if bits != 0 {
			if err := checkPosixAccess(existingInfo, user, gids, bits); err != nil {
				return nil, err
			}
		}
	} else if errors.Is(statErr, os.ErrNotExist) && (flag&os.O_CREATE) != 0 {
		if err := checkPosixAccess(parentInfo, user, gids, 3); err != nil {
			return nil, err
		}
		creatingNew = true
	}

	f, err := root.OpenFile(rel, flag, perm)
	if err != nil {
		return nil, err
	}
	if creatingNew && os.Geteuid() == 0 && user != nil && user.UID > 0 {
		_ = f.Chown(int(user.UID), targetCreateGID(parentInfo, user))
	}
	return f, nil
}

func (d confinedWebdavDir) RemoveAll(ctx context.Context, name string) error {
	rel, err := cleanWebdavRelPath(name)
	if err != nil {
		return err
	}
	if rel == "." {
		return os.ErrInvalid
	}
	root, err := os.OpenRoot(d.baseDir)
	if err != nil {
		return err
	}
	defer root.Close()

	user := webdavUserFromContext(ctx)
	gids := resolveCallerGIDs(user)
	parentInfo, err := d.checkTraverseAndParent(root, rel, user, gids)
	if err != nil {
		return err
	}
	if err := checkPosixAccess(parentInfo, user, gids, 3); err != nil {
		return err
	}
	if targetInfo, sErr := root.Stat(rel); sErr == nil {
		if err := checkStickyBitModify(parentInfo, targetInfo, user); err != nil {
			return err
		}
		if targetInfo.IsDir() && user != nil && user.UID > 0 && user.Username != "root" {
			fsRel := filepath.ToSlash(rel)
			walkErr := fs.WalkDir(root.FS(), fsRel, func(p string, de fs.DirEntry, wErr error) error {
				if wErr != nil {
					return wErr
				}
				if de.IsDir() {
					info, iErr := de.Info()
					if iErr != nil {
						return iErr
					}
					return checkPosixAccess(info, user, gids, 3)
				}
				return nil
			})
			if walkErr != nil {
				return walkErr
			}
		}
	}
	return root.RemoveAll(rel)
}

func (d confinedWebdavDir) Rename(ctx context.Context, oldName, newName string) error {
	oldRel, err := cleanWebdavRelPath(oldName)
	if err != nil {
		return err
	}
	newRel, err := cleanWebdavRelPath(newName)
	if err != nil {
		return err
	}
	if oldRel == "." || newRel == "." {
		return os.ErrInvalid
	}
	root, err := os.OpenRoot(d.baseDir)
	if err != nil {
		return err
	}
	defer root.Close()

	user := webdavUserFromContext(ctx)
	gids := resolveCallerGIDs(user)
	oldParent, err := d.checkTraverseAndParent(root, oldRel, user, gids)
	if err != nil {
		return err
	}
	if err := checkPosixAccess(oldParent, user, gids, 3); err != nil {
		return err
	}
	oldTarget, err := root.Stat(oldRel)
	if err != nil {
		return err
	}
	if err := checkStickyBitModify(oldParent, oldTarget, user); err != nil {
		return err
	}

	newParent, err := d.checkTraverseAndParent(root, newRel, user, gids)
	if err != nil {
		return err
	}
	if err := checkPosixAccess(newParent, user, gids, 3); err != nil {
		return err
	}
	if newTarget, sErr := root.Stat(newRel); sErr == nil {
		if err := checkStickyBitModify(newParent, newTarget, user); err != nil {
			return err
		}
	}

	return root.Rename(oldRel, newRel)
}

func (d confinedWebdavDir) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	rel, err := cleanWebdavRelPath(name)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.baseDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	user := webdavUserFromContext(ctx)
	gids := resolveCallerGIDs(user)
	if _, err := d.checkTraverseAndParent(root, rel, user, gids); err != nil {
		return nil, err
	}
	return root.Stat(rel)
}

type WebdavAdapter struct {
	mu            sync.RWMutex
	stateDir      string
	shares        map[string]domain.WebdavShare
	handlers      map[string]*webdav.Handler
	rootHandlers  map[string]*webdav.Handler
	lockSystems   map[string]webdav.LockSystem
	authenticator func(ctx context.Context, username, password string) (*domain.User, error)

	authMu       sync.Mutex
	authAttempts map[string]*webdavAuthAttempt
}

func NewWebdavAdapter(stateDir ...string) *WebdavAdapter {
	a := &WebdavAdapter{
		shares:       make(map[string]domain.WebdavShare),
		handlers:     make(map[string]*webdav.Handler),
		rootHandlers: make(map[string]*webdav.Handler),
		lockSystems:  make(map[string]webdav.LockSystem),
		authAttempts: make(map[string]*webdavAuthAttempt),
	}
	if len(stateDir) > 0 && stateDir[0] != "" {
		a.stateDir = stateDir[0]
		a.loadShares()
	}
	return a
}

func (a *WebdavAdapter) SetAuthenticator(fn func(ctx context.Context, username, password string) (*domain.User, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.authenticator = fn
}

func (a *WebdavAdapter) loadShares() {
	if a.stateDir == "" {
		return
	}
	filePath := filepath.Join(a.stateDir, "webdav_shares.json")
	data, err := os.ReadFile(filePath)
	if err != nil {
		return
	}
	var loaded []domain.WebdavShare
	if err := json.Unmarshal(data, &loaded); err != nil {
		return
	}
	for _, s := range loaded {
		if err := s.Validate(); err == nil {
			_ = a.registerShare(s)
		}
	}
}

func (a *WebdavAdapter) saveShares() {
	if a.stateDir == "" {
		return
	}
	_ = os.MkdirAll(a.stateDir, 0o700)
	filePath := filepath.Join(a.stateDir, "webdav_shares.json")
	list := make([]domain.WebdavShare, 0, len(a.shares))
	for _, s := range a.shares {
		list = append(list, s)
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filePath, data, 0o600)
}

func (a *WebdavAdapter) registerShare(s domain.WebdavShare) error {
	if s.ShareName == "" {
		s.ShareName = s.ID
	}
	s.URLPrefix = "/dav/" + s.ID
	_ = os.MkdirAll(s.Path, 0o755)
	a.shares[s.ID] = s

	ls, ok := a.lockSystems[s.ID]
	if !ok || ls == nil {
		ls = webdav.NewMemLS()
		a.lockSystems[s.ID] = ls
	}
	fsys := confinedWebdavDir{baseDir: s.Path}
	a.handlers[s.ID] = &webdav.Handler{
		Prefix:     s.URLPrefix,
		FileSystem: fsys,
		LockSystem: ls,
	}
	a.rootHandlers[s.ID] = &webdav.Handler{
		Prefix:     "/" + s.ID,
		FileSystem: fsys,
		LockSystem: ls,
	}
	return nil
}

func rateLimitBucketKey(remoteAddr, username string) string {
	return domain.NormalizeClientIP(remoteAddr) + "|" + username
}

func (a *WebdavAdapter) checkBasicAuthRateLimit(bucketKey string) error {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	if a.authAttempts == nil {
		return nil
	}
	st, ok := a.authAttempts[bucketKey]
	if !ok {
		return nil
	}
	now := time.Now()
	if !st.blockedUntil.IsZero() && now.Before(st.blockedUntil) {
		return domain.ErrResourceExhausted
	}
	if now.Sub(st.windowStart) > webdavAuthWindow {
		delete(a.authAttempts, bucketKey)
	}
	return nil
}

func (a *WebdavAdapter) evictAuthBucketsLocked(now time.Time) {
	for k, st := range a.authAttempts {
		if now.Sub(st.windowStart) > webdavAuthWindow && (st.blockedUntil.IsZero() || now.After(st.blockedUntil)) {
			delete(a.authAttempts, k)
		}
	}
	if len(a.authAttempts) < webdavMaxAuthBuckets {
		return
	}
	var oldestKey string
	var oldestTime time.Time
	for k, st := range a.authAttempts {
		if oldestKey == "" || st.windowStart.Before(oldestTime) {
			oldestKey = k
			oldestTime = st.windowStart
		}
	}
	if oldestKey != "" {
		delete(a.authAttempts, oldestKey)
	}
}

func (a *WebdavAdapter) recordBasicAuthFailure(bucketKey string) {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	if a.authAttempts == nil {
		a.authAttempts = make(map[string]*webdavAuthAttempt)
	}
	now := time.Now()
	st, ok := a.authAttempts[bucketKey]
	if !ok || now.Sub(st.windowStart) > webdavAuthWindow {
		if !ok && len(a.authAttempts) >= webdavMaxAuthBuckets {
			a.evictAuthBucketsLocked(now)
		}
		st = &webdavAuthAttempt{windowStart: now}
		a.authAttempts[bucketKey] = st
	}
	st.failures++
	if st.failures >= webdavMaxAuthFailures {
		st.blockedUntil = now.Add(webdavAuthBlockTime)
	}
}

func (a *WebdavAdapter) clearBasicAuthFailures(bucketKey string) {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	delete(a.authAttempts, bucketKey)
}

func (a *WebdavAdapter) authenticateBasic(
	ctx context.Context,
	w http.ResponseWriter,
	remoteAddr string,
	realm string,
	authenticator func(ctx context.Context, username, password string) (*domain.User, error),
	username, password string,
) (*domain.User, bool) {
	cleanUser := strings.TrimSpace(username)
	bucketKey := rateLimitBucketKey(remoteAddr, cleanUser)
	if err := a.checkBasicAuthRateLimit(bucketKey); err != nil {
		http.Error(w, "Too many failed authentication attempts; please try again later", http.StatusTooManyRequests)
		return nil, false
	}
	ctx = domain.WithClientIP(ctx, remoteAddr)
	user, err := authenticator(ctx, username, password)
	if err != nil {
		if errors.Is(err, domain.ErrResourceExhausted) {
			http.Error(w, "Too many failed authentication attempts; please try again later", http.StatusTooManyRequests)
			return nil, false
		}
		a.recordBasicAuthFailure(bucketKey)
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Basic realm=%q`, realm))
		http.Error(w, "Unauthorized: invalid username or password", http.StatusUnauthorized)
		return nil, false
	}
	if user != nil && user.Locked {
		a.recordBasicAuthFailure(bucketKey)
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Basic realm=%q`, realm))
		http.Error(w, "Unauthorized: account is locked", http.StatusUnauthorized)
		return nil, false
	}
	a.clearBasicAuthFailures(bucketKey)
	return user, true
}

func (a *WebdavAdapter) ListShares(ctx context.Context) ([]domain.WebdavShare, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]domain.WebdavShare, 0, len(a.shares))
	for _, s := range a.shares {
		out = append(out, s)
	}
	return out, nil
}

func (a *WebdavAdapter) GetShare(ctx context.Context, id string) (*domain.WebdavShare, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s, ok := a.shares[id]
	if !ok {
		return nil, fmt.Errorf("%w: webdav share %q", domain.ErrNotFound, id)
	}
	cp := s
	return &cp, nil
}

func (a *WebdavAdapter) CreateShare(ctx context.Context, share domain.WebdavShare) (*domain.WebdavShare, error) {
	share.ShareName = share.ID
	if err := share.Validate(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.shares[share.ID]; exists {
		return nil, fmt.Errorf("%w: webdav share %q", domain.ErrAlreadyExists, share.ID)
	}
	_ = a.registerShare(share)
	a.saveShares()
	cp := a.shares[share.ID]
	return &cp, nil
}

func (a *WebdavAdapter) UpdateShare(ctx context.Context, share domain.WebdavShare, fields []string) (*domain.WebdavShare, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	existing, ok := a.shares[share.ID]
	if !ok {
		return nil, fmt.Errorf("%w: webdav share %q", domain.ErrNotFound, share.ID)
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

	if hasField("path") && (!applyAll || share.Path != "") {
		existing.Path = share.Path
	}
	if hasField("description") {
		existing.Description = share.Description
	}
	if hasField("read_only", "readOnly") {
		existing.ReadOnly = share.ReadOnly
	}
	if hasField("enabled") {
		existing.Enabled = share.Enabled
	}
	if hasField("allowed_users", "allowedUsers") && (!applyAll || share.AllowedUsers != nil) {
		existing.AllowedUsers = share.AllowedUsers
	}
	if hasField("allowed_groups", "allowedGroups") && (!applyAll || share.AllowedGroups != nil) {
		existing.AllowedGroups = share.AllowedGroups
	}
	if err := existing.Validate(); err != nil {
		return nil, err
	}
	_ = a.registerShare(existing)
	a.saveShares()
	cp := a.shares[share.ID]
	return &cp, nil
}

func (a *WebdavAdapter) DeleteShare(ctx context.Context, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.shares[id]; !exists {
		return fmt.Errorf("%w: webdav share %q", domain.ErrNotFound, id)
	}
	delete(a.shares, id)
	delete(a.handlers, id)
	delete(a.rootHandlers, id)
	delete(a.lockSystems, id)
	a.saveShares()
	return nil
}

// IsUserAuthorized reports whether user is permitted to access share.
func IsUserAuthorizedForWebdav(user *domain.User, share domain.WebdavShare) bool {
	if user == nil {
		return false
	}
	if len(share.AllowedUsers) == 0 && len(share.AllowedGroups) == 0 {
		return true
	}
	for _, u := range share.AllowedUsers {
		if u == user.Username {
			return true
		}
	}
	for _, g := range share.AllowedGroups {
		cleanG := strings.TrimPrefix(g, "@")
		if cleanG == user.PrimaryGroup {
			return true
		}
		for _, sg := range user.SupplementaryGroups {
			if cleanG == sg {
				return true
			}
		}
	}
	return false
}

func (a *WebdavAdapter) isUserAuthorized(user *domain.User, share domain.WebdavShare) bool {
	return IsUserAuthorizedForWebdav(user, share)
}

func serveRootPropfind(w http.ResponseWriter, r *http.Request, shares []domain.WebdavShare, useDavPrefix bool) {
	depth := strings.TrimSpace(r.Header.Get("Depth"))
	if depth == "" {
		depth = "1"
	}
	rootHref := "/"
	if useDavPrefix {
		rootHref = "/dav/"
	}

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("DAV", "1, 2")
	w.WriteHeader(http.StatusMultiStatus)

	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	sb.WriteString(`<D:multistatus xmlns:D="DAV:">`)
	fmt.Fprintf(&sb, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype><D:displayname>dav</D:displayname></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, html.EscapeString(rootHref))
	if depth != "0" {
		for _, s := range shares {
			shareHref := "/" + url.PathEscape(s.ID) + "/"
			if useDavPrefix {
				shareHref = "/dav/" + url.PathEscape(s.ID) + "/"
			}
			fmt.Fprintf(&sb, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype><D:displayname>%s</D:displayname></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`,
				html.EscapeString(shareHref),
				html.EscapeString(s.ID),
			)
		}
	}
	sb.WriteString(`</D:multistatus>`)
	_, _ = w.Write([]byte(sb.String()))
}

// ServeHTTP serves WebDAV requests with HTTP Basic Auth, Read-Only enforcement,
// POSIX DAC permission checks, and rich HTML directory auto-indexing for web browsers.
func (a *WebdavAdapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	useDavPrefix := r.URL.Path == "/dav" || strings.HasPrefix(r.URL.Path, "/dav/")
	var trimmed string
	switch {
	case r.URL.Path == "/dav":
		trimmed = ""
	case strings.HasPrefix(r.URL.Path, "/dav/"):
		trimmed = strings.TrimPrefix(r.URL.Path, "/dav/")
	default:
		trimmed = strings.TrimPrefix(r.URL.Path, "/")
	}

	parts := strings.SplitN(trimmed, "/", 2)
	shareID := parts[0]
	subPath := ""
	if len(parts) > 1 {
		subPath = parts[1]
	}

	// Root access on WebDAV endpoint -> require auth, then support OPTIONS, PROPFIND, GET, and HEAD
	if shareID == "" {
		a.mu.RLock()
		sharesList := make([]domain.WebdavShare, 0, len(a.shares))
		for _, s := range a.shares {
			if s.Enabled {
				sharesList = append(sharesList, s)
			}
		}
		authenticator := a.authenticator
		a.mu.RUnlock()

		username, password, hasAuth := r.BasicAuth()
		if !hasAuth {
			w.Header().Set("WWW-Authenticate", `Basic realm="NAS WebDAV"`)
			http.Error(w, "Unauthorized: authentication required", http.StatusUnauthorized)
			return
		}

		if authenticator == nil {
			w.Header().Set("WWW-Authenticate", `Basic realm="NAS WebDAV"`)
			http.Error(w, "Unauthorized: authentication backend is not configured", http.StatusUnauthorized)
			return
		}

		user, okAuth := a.authenticateBasic(r.Context(), w, r.RemoteAddr, "NAS WebDAV", authenticator, username, password)
		if !okAuth {
			return
		}

		authorizedShares := make([]domain.WebdavShare, 0, len(sharesList))
		for _, s := range sharesList {
			if a.isUserAuthorized(user, s) {
				authorizedShares = append(authorizedShares, s)
			}
		}
		if len(authorizedShares) == 0 && (user == nil || !user.IsAdmin || len(sharesList) > 0) {
			http.Error(w, fmt.Sprintf("Forbidden: user %q not permitted to access any WebDAV share", username), http.StatusForbidden)
			return
		}

		switch r.Method {
		case http.MethodOptions:
			w.Header().Set("DAV", "1, 2")
			w.Header().Set("MS-Author-Via", "DAV")
			w.Header().Set("Allow", allowWebdavReadOnly)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			serveSharesIndex(w, r, authorizedShares, user != nil && user.IsAdmin, useDavPrefix, false)
		case http.MethodHead:
			serveSharesIndex(w, r, authorizedShares, user != nil && user.IsAdmin, useDavPrefix, true)
		case "PROPFIND":
			serveRootPropfind(w, r, authorizedShares, useDavPrefix)
		default:
			w.Header().Set("Allow", allowWebdavReadOnly)
			http.Error(w, "Method not allowed on WebDAV root", http.StatusMethodNotAllowed)
		}
		return
	}

	a.mu.RLock()
	share, ok := a.shares[shareID]
	var handler *webdav.Handler
	if useDavPrefix {
		handler = a.handlers[shareID]
	} else {
		handler = a.rootHandlers[shareID]
	}
	authenticator := a.authenticator
	a.mu.RUnlock()

	if !ok || !share.Enabled || handler == nil {
		http.Error(w, fmt.Sprintf("WebDAV share %q not found or disabled", shareID), http.StatusNotFound)
		return
	}

	var authedUser *domain.User
	// Enforce HTTP Basic Auth if authenticator is configured or if allowed identity is specified
	if authenticator != nil || len(share.AllowedUsers) > 0 || len(share.AllowedGroups) > 0 {
		realm := fmt.Sprintf("NAS WebDAV (%s)", share.ID)
		username, password, hasAuth := r.BasicAuth()
		if !hasAuth {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Basic realm=%q`, realm))
			http.Error(w, "Unauthorized: authentication required", http.StatusUnauthorized)
			return
		}
		if authenticator == nil {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Basic realm=%q`, realm))
			http.Error(w, "Unauthorized: authentication backend is not configured", http.StatusUnauthorized)
			return
		}

		user, okAuth := a.authenticateBasic(r.Context(), w, r.RemoteAddr, realm, authenticator, username, password)
		if !okAuth {
			return
		}
		if !a.isUserAuthorized(user, share) {
			http.Error(w, fmt.Sprintf("Forbidden: user %q not permitted to access share %q", username, share.ID), http.StatusForbidden)
			return
		}
		authedUser = user
		r = r.WithContext(withWebdavUser(r.Context(), user))
	}

	if r.Method == http.MethodOptions {
		w.Header().Set("DAV", "1, 2")
		w.Header().Set("MS-Author-Via", "DAV")
		if share.ReadOnly {
			w.Header().Set("Allow", allowWebdavReadOnly)
		} else {
			w.Header().Set("Allow", allowWebdavReadWrite)
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	if r.Method == http.MethodTrace || r.Method == http.MethodPost {
		if share.ReadOnly {
			w.Header().Set("Allow", allowWebdavReadOnly)
		} else {
			w.Header().Set("Allow", allowWebdavReadWrite)
		}
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Enforce Read-Only restrictions on mutating methods
	if share.ReadOnly {
		switch r.Method {
		case http.MethodPut, http.MethodDelete, "MKCOL", "MOVE", "COPY", "PROPPATCH", "LOCK", "UNLOCK":
			http.Error(w, "WebDAV share is read-only", http.StatusForbidden)
			return
		}
	}

	// Browser Auto-Index check on GET or HEAD (confined via os.Root so symlinks cannot escape share.Path)
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if rel, relErr := cleanWebdavRelPath(subPath); relErr == nil {
			if root, rootErr := os.OpenRoot(share.Path); rootErr == nil {
				gids := resolveCallerGIDs(authedUser)
				_, travErr := (confinedWebdavDir{baseDir: share.Path}).checkTraverseAndParent(root, rel, authedUser, gids)
				fi, statErr := root.Stat(rel)
				_ = root.Close()
				if travErr != nil {
					if errors.Is(travErr, os.ErrPermission) {
						http.Error(w, "Forbidden", http.StatusForbidden)
						return
					}
				} else if statErr == nil && fi.IsDir() {
					if err := checkPosixAccess(fi, authedUser, gids, 5); err != nil {
						http.Error(w, "Forbidden", http.StatusForbidden)
						return
					}
					// Ensure trailing slash for browser relative URL resolution
					if !strings.HasSuffix(r.URL.Path, "/") {
						http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
						return
					}

					cleanRel := "/"
					if rel != "." {
						cleanRel = "/" + filepath.ToSlash(rel)
					}
					diskPath := filepath.Join(share.Path, rel)
					// Render rich auto-index HTML (never auto-execute raw index.html from user shares)
					serveAutoIndex(w, r, share, cleanRel, diskPath, authedUser != nil && authedUser.IsAdmin, useDavPrefix, r.Method == http.MethodHead)
					return
				}
			}
		}
	}

	// Isolate downloaded/inline shared files from executing scripts in the NAS Web UI origin
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")

	handler.ServeHTTP(w, r)
}
