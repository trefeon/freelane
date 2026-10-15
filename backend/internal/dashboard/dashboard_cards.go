package dashboard

import (
	"freelane/backend/internal/config"
)

// --- config view ---

type configData struct {
	EnvContent string     `json:"env_content"`
	HasEnvFile bool       `json:"has_env_file"`
	Effective  []configKV `json:"effective"`
}

type configKV struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

func (d *Dashboard) configData() configData {
	cfg := d.cfg()
	cd := configData{}
	// Unified store (Lane D): env_content is a live export rendered from
	// the mem snapshot, never a file read — the .env file is boot seed
	// only, so its bytes go stale the moment an overlay row diverges.
	// has_env_file stays an existence probe for the export banner (file
	// content never enters the request path).
	cd.HasEnvFile = config.ResolveEnvFile() != ""
	cd.EnvContent = renderEnvExport(cfg)
	// Effective values come from the config package's own catalog-driven
	// rendering (issue #288): one key map, no per-key switch here.
	for _, entry := range cfg.Data() {
		cd.Effective = append(cd.Effective, configKV{
			Key:    entry.Key,
			Value:  entry.Value,
			Secret: entry.Secret,
		})
	}
	return cd
}
