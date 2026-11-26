//go:build !linux

package app

import (
	"os"
	"sync"
)

func comparisonOpenFlags() int { return os.O_RDONLY }

var publicationMu sync.Mutex

func lockPublication(_ *os.Root) (func(), error) {
	publicationMu.Lock()
	return publicationMu.Unlock, nil
}
