package ops

import (
	"time"

	"github.com/getfusi/mini/internal/config"
	"github.com/getfusi/mini/internal/response"
)

func PurgeExpiredResponses(configDir string, now time.Time) (removed int, freed int64, err error) {
	cfg, err := config.LoadMain(configDir)
	if err != nil {
		return 0, 0, err
	}
	return response.RemoveExpired(response.StoreConfigFrom(cfg, configDir), now)
}
