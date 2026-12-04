//go:build !(linux || darwin)

package selfupdate

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

var (
	unsupportedOSLocksMu sync.Mutex
	unsupportedOSLocks   = map[string]struct{}{}
)

// acquireBinaryLock 在不支持自更新的平台上提供进程内互斥与锁文件可写性校验。
// Detect() 会先以 unsupported_os 阻断，真实生产路径不会到达此处。
func acquireBinaryLock(execPath string) (func(), error) {
	f, err := os.OpenFile(execPath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open update lock: %w", err)
	}
	_ = f.Close()

	key := filepath.Clean(execPath)
	unsupportedOSLocksMu.Lock()
	if _, held := unsupportedOSLocks[key]; held {
		unsupportedOSLocksMu.Unlock()
		return nil, ErrUpdateInProgress
	}
	unsupportedOSLocks[key] = struct{}{}
	unsupportedOSLocksMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			unsupportedOSLocksMu.Lock()
			delete(unsupportedOSLocks, key)
			unsupportedOSLocksMu.Unlock()
		})
	}, nil
}
