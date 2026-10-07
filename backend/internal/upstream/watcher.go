package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// VersionWatcher polls registry.npmjs.org in the background to detect newer
// releases of the freebuff CLI wrapper, enabling zero-downtime hot-reloading
// so accounts are not suddenly banned for sending stale version headers.
type VersionWatcher struct {
	client   *http.Client
	interval time.Duration
	logger   *slog.Logger

	running atomic.Bool
	stopCh  chan struct{}
	wg      sync.WaitGroup

	mu          sync.RWMutex
	lastChecked time.Time
	liveVersion string
	hasDrift    bool
	lastError   string
}

type npmPackageResponse struct {
	Version string `json:"version"`
}

// NewVersionWatcher creates a background watcher polling every interval (default 15m).
func NewVersionWatcher(interval time.Duration, logger *slog.Logger) *VersionWatcher {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &VersionWatcher{
		client:   &http.Client{Timeout: 10 * time.Second},
		interval: interval,
		logger:   logger,
		stopCh:   make(chan struct{}),
	}
}

// Start launches the background watcher goroutine.
func (w *VersionWatcher) Start(ctx context.Context) {
	if !w.running.CompareAndSwap(false, true) {
		return
	}
	w.wg.Add(1)
	go w.loop(ctx)
}

// Stop shuts down the watcher.
func (w *VersionWatcher) Stop() {
	if !w.running.CompareAndSwap(true, false) {
		return
	}
	close(w.stopCh)
	w.wg.Wait()
}

func (w *VersionWatcher) loop(ctx context.Context) {
	defer w.wg.Done()
	// Run initial check after a short 5-second warmup
	warmupTimer := time.NewTimer(5 * time.Second)
	select {
	case <-ctx.Done():
		warmupTimer.Stop()
		return
	case <-w.stopCh:
		warmupTimer.Stop()
		return
	case <-warmupTimer.C:
		_ = w.checkOnce(ctx)
	}

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stopCh:
			return
		case <-ticker.C:
			_ = w.checkOnce(ctx)
		}
	}
}

// CheckOnce performs a single fetch against npm registry and updates facts.
func (w *VersionWatcher) CheckOnce(ctx context.Context) error {
	return w.checkOnce(ctx)
}

func (w *VersionWatcher) checkOnce(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://registry.npmjs.org/freebuff/latest", nil)
	if err != nil {
		w.recordResult("", false, err.Error())
		return err
	}
	req.Header.Set("User-Agent", "freebuff-proxy-watcher/1.0")
	req.Header.Set("Accept", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		w.recordResult("", false, err.Error())
		w.logger.Debug("upstream: version watcher check failed", "err", err)
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("npm registry HTTP %d", resp.StatusCode)
		w.recordResult("", false, err.Error())
		return err
	}

	var pkg npmPackageResponse
	if err := json.NewDecoder(resp.Body).Decode(&pkg); err != nil {
		w.recordResult("", false, err.Error())
		return err
	}

	live := pkg.Version
	current := GetRuntimeWireFacts().VendorVersion
	drift := live != "" && live != current

	w.recordResult(live, drift, "")

	if drift {
		w.logger.Info("upstream: new vendor version detected",
			"current_runtime", current,
			"live_npm", live,
		)
		// Safely update runtime facts in memory
		SetRuntimeVendorVersion(live)
		w.logger.Info("upstream: safely hot-reloaded runtime version facts", "version", live)
	}

	return nil
}

func (w *VersionWatcher) recordResult(live string, drift bool, errStr string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastChecked = time.Now()
	if live != "" {
		w.liveVersion = live
	}
	w.hasDrift = drift
	w.lastError = errStr
}

// Status reports the live watcher inspection facts.
func (w *VersionWatcher) Status() (lastChecked time.Time, liveVer string, drift bool, errStr string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.lastChecked, w.liveVersion, w.hasDrift, w.lastError
}
