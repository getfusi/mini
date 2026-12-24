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

func (p *tokenProvider) lockRefresh(ctx context.Context) (*refreshLock, error) {
	// Never replace or remove this file, because processes would then lock different files.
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
