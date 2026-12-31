package configui

import (
	"crypto/sha256"
	"encoding/base64"
	"time"

	"github.com/getfusi/mini/internal/randutil"
)

// LinkLifetime outlasts a browser's cold start and a person reading the terminal before clicking; the link
// still works only once, so it opens one session however long it lives.
const LinkLifetime = 10 * time.Minute

const (
	idleTimeout     = time.Hour
	sessionCap      = 8 * time.Hour
	janitorInterval = time.Minute
)

type entry struct {
	server  string
	folder  string
	expires time.Time
}

type session struct {
	server     string
	folder     string
	created    time.Time
	lastActive time.Time
}

func (s *session) expiresAt() time.Time {
	idle, capped := s.lastActive.Add(idleTimeout), s.created.Add(sessionCap)
	if idle.Before(capped) {
		return idle
	}
	return capped
}

func newSecret() string { return base64.RawURLEncoding.EncodeToString(randutil.Bytes(32)) }

// secretKey indexes the maps by a hash of the secret, so a map lookup's timing reveals nothing about it.
func secretKey(secret string) [sha256.Size]byte { return sha256.Sum256([]byte(secret)) }
