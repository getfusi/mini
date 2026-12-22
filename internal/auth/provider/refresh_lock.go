package provider

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/getfusi/mini/internal/auth"
)

type refreshLock struct {
	file   *os.File
	waited bool
}

// SaveLogin replaces the token file. Lock a stable sibling and leave it in place
// so every process, including one already waiting, locks the same file.
func (p *tokenProvider) lockRefresh(ctx context.Context) (*refreshLock, error) {
	path := auth.TokenPath(p.configDir, p.server.Name) + ".lock"
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	lock := &refreshLock{file: f}
	for ctx.Err() == nil {
		locked, err := tryRefreshLock(f)
		if err != nil {
			return nil, errors.Join(err, f.Close())
		}
		if locked {
			return lock, nil
		}
		lock.waited = true
		select {
		case <-ctx.Done():
		case <-p.clock.After(25 * time.Millisecond):
		}
	}
	return nil, errors.Join(ctx.Err(), f.Close())
}
