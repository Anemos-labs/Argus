//go:build !linux && !darwin && !freebsd && !dragonfly && !netbsd && !openbsd

package memory

import (
	"os"
	"sync"
)

// On platforms without directory flock support, use one service process.
var localLock sync.Mutex

func lockDirectory(_ *os.File) (func(), error) {
	localLock.Lock()
	return localLock.Unlock, nil
}
