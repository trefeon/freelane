package upstream

import (
	"freebuff-proxy/backend/internal/wirefacts"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// RuntimeWireFacts carries version facts that can be dynamically updated at runtime
// without requiring container redeployment when upstream releases non-breaking CLI updates.
type RuntimeWireFacts struct {
	VendorVersion string    `json:"vendor_version"`
	BunVersion    string    `json:"bun_version"`
	FreebuffCliUA string    `json:"freebuff_cli_ua"`
	BunUserAgent  string    `json:"bun_user_agent"`
	UpdatedAt     time.Time `json:"updated_at"`
}

var currentWireFacts atomic.Pointer[RuntimeWireFacts]

func init() {
	v := wirefacts.VendorVersion
	if envOverride := strings.TrimSpace(os.Getenv("VENDOR_VERSION_OVERRIDE")); envOverride != "" {
		v = envOverride
	}
	facts := newRuntimeWireFacts(v, wirefacts.BunVersion)
	currentWireFacts.Store(facts)
	freebuffCliUA = facts.FreebuffCliUA
	bunUserAgent = facts.BunUserAgent
}

func newRuntimeWireFacts(vendorVer, bunVer string) *RuntimeWireFacts {
	return &RuntimeWireFacts{
		VendorVersion: vendorVer,
		BunVersion:    bunVer,
		FreebuffCliUA: "Freebuff-CLI/" + vendorVer,
		BunUserAgent:  "Bun/" + firstOfN(bunVer, "1.3.14"),
		UpdatedAt:     time.Now(),
	}
}

// GetRuntimeWireFacts returns the live runtime facts container.
func GetRuntimeWireFacts() *RuntimeWireFacts {
	facts := currentWireFacts.Load()
	if facts == nil {
		facts = newRuntimeWireFacts(wirefacts.VendorVersion, wirefacts.BunVersion)
		currentWireFacts.Store(facts)
	}
	return facts
}

// GetFreebuffCliUA returns the active User-Agent string for ads and CLI requests.
func GetFreebuffCliUA() string {
	return GetRuntimeWireFacts().FreebuffCliUA
}

// GetBunUserAgent returns the active User-Agent string for session requests.
func GetBunUserAgent() string {
	return GetRuntimeWireFacts().BunUserAgent
}

// SetRuntimeVendorVersion safely updates the runtime vendor version in memory.
func SetRuntimeVendorVersion(v string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return
	}
	facts := newRuntimeWireFacts(v, wirefacts.BunVersion)
	currentWireFacts.Store(facts)
	freebuffCliUA = facts.FreebuffCliUA
	bunUserAgent = facts.BunUserAgent
}
