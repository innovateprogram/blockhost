package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"blockhost/daemon/internal/store"
)

const (
	KindSession = "session"
	KindAPI     = "api"

	keyAdminHash = "admin_hash"
	keySetupDone = "setup_done"
	keySetupCode = "setup_code"

	SessionTTL = 30 * 24 * time.Hour
)

var ErrNotSetUp = errors.New("setup is not finished")

type Auth struct {
	store *store.Store

	mu       sync.Mutex
	failures map[string]*failure
	touched  map[string]time.Time
}

type failure struct {
	count int
	until time.Time
}

func New(st *store.Store) (*Auth, error) {
	a := &Auth{store: st, failures: map[string]*failure{}, touched: map[string]time.Time{}}
	if !a.SetupDone() {
		if _, ok, err := st.Setting(keySetupCode); err != nil {
			return nil, err
		} else if !ok {
			if err := st.SetSetting(keySetupCode, newSetupCode()); err != nil {
				return nil, err
			}
		}
	}
	return a, nil
}

func newSetupCode() string {
	b := make([]byte, 5)
	rand.Read(b)
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	return s[:4] + "-" + s[4:8]
}

func (a *Auth) SetupDone() bool {
	v, _, _ := a.store.Setting(keySetupDone)
	return v == "1"
}

func (a *Auth) SetupCode() string {
	v, _, _ := a.store.Setting(keySetupCode)
	return v
}

func (a *Auth) CheckSetupCode(code string) bool {
	want := a.SetupCode()
	got := strings.ToUpper(strings.TrimSpace(code))
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func ValidatePassword(pw string) error {
	if len(pw) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	if len(pw) > 256 {
		return errors.New("password is too long")
	}
	return nil
}

func (a *Auth) CompleteSetup(password string) error {
	if err := a.SetPassword(password); err != nil {
		return err
	}
	if err := a.store.SetSetting(keySetupDone, "1"); err != nil {
		return err
	}
	return a.store.DeleteSetting(keySetupCode)
}

func (a *Auth) SetPassword(password string) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	return a.store.SetSetting(keyAdminHash, hashPassword(password))
}

func (a *Auth) CheckPassword(password string) bool {
	h, ok, err := a.store.Setting(keyAdminHash)
	if err != nil || !ok {
		return false
	}
	return verifyPassword(h, password)
}

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
)

func idKey(pw, salt []byte, t, m uint32, p uint8, n uint32) []byte {
	key := argon2.IDKey(pw, salt, t, m, p, n)
	go debug.FreeOSMemory()
	return key
}

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := idKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key))
}

func verifyPassword(encoded, pw string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := idKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func (a *Auth) Allowed(ip string) (bool, time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, ok := a.failures[ip]
	if !ok {
		return true, 0
	}
	if wait := time.Until(f.until); wait > 0 {
		return false, wait
	}
	return true, 0
}

func (a *Auth) Failed(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, ok := a.failures[ip]
	if !ok {
		f = &failure{}
		a.failures[ip] = f
	}
	f.count++
	if f.count >= 5 {
		d := time.Duration(1<<min(f.count-5, 6)) * 15 * time.Second
		f.until = time.Now().Add(d)
	}
}

func (a *Auth) Succeeded(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.failures, ip)
}

func hashToken(plain string) string {
	h := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(h[:])
}

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (a *Auth) Issue(kind, name string) (string, store.Token, error) {
	plain := "bh_" + randomString(32)
	now := time.Now()
	t := store.Token{
		ID:       randomString(9),
		Hash:     hashToken(plain),
		Kind:     kind,
		Name:     name,
		Created:  now.Unix(),
		LastUsed: now.Unix(),
	}
	if kind == KindSession {
		t.Expires = now.Add(SessionTTL).Unix()
	}
	if err := a.store.InsertToken(t); err != nil {
		return "", t, err
	}
	return plain, t, nil
}

func (a *Auth) Verify(plain string) (store.Token, bool) {
	if !strings.HasPrefix(plain, "bh_") {
		return store.Token{}, false
	}
	t, ok, err := a.store.TokenByHash(hashToken(plain))
	if err != nil || !ok {
		return store.Token{}, false
	}
	now := time.Now()
	if t.Expires > 0 && now.Unix() > t.Expires {
		a.store.DeleteToken(t.ID)
		return store.Token{}, false
	}
	a.mu.Lock()
	last := a.touched[t.ID]
	due := now.Sub(last) > time.Minute
	if due {
		a.touched[t.ID] = now
	}
	a.mu.Unlock()
	if due {
		exp := t.Expires
		if t.Kind == KindSession {
			exp = now.Add(SessionTTL).Unix()
		}
		a.store.TouchToken(t.ID, now.Unix(), exp)
	}
	return t, true
}

func (a *Auth) Revoke(id string) (bool, error) {
	return a.store.DeleteToken(id)
}

func (a *Auth) RevokeSessions() error {
	return a.store.DeleteTokens(KindSession)
}

func (a *Auth) Tokens() ([]store.Token, error) {
	return a.store.Tokens(KindAPI)
}

func (a *Auth) Prune() {
	a.store.PruneTokens(time.Now().Unix())
}
