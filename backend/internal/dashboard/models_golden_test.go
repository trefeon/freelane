package dashboard

import (
	"encoding/json"
	"freebuff-proxy/backend/internal/config"
	"freebuff-proxy/backend/internal/pool"
	"freebuff-proxy/backend/internal/registry"
	"freebuff-proxy/backend/internal/session"
	"freebuff-proxy/backend/internal/testutil"
	"freebuff-proxy/backend/internal/upstream"
	"testing"
	"time"
)

// goldenPool builds a 3-token pool carrying varied Freebucks state — a
// priced token, an off-peak token, and a plan-gated token — so the models
// view model exercises prices, list prices, notices, offers, the plan
// verdict and maxSpendable.
func goldenPool(t *testing.T) *pool.Pool {
	t.Helper()
	cfg := &config.Config{
		AuthTokens:         []string{"tok-0", "tok-1", "tok-2"},
		ListenAddr:         "127.0.0.1:3457",
		RotationInterval:   time.Hour,
		RequestTimeout:     15 * time.Minute,
		SessionCallTimeout: 5 * time.Second,
		RegistryRefresh:    6 * time.Hour,
		UpstreamBaseURL:    "https://www.codebuff.com",
	}
	mock := testutil.NewMock()
	t.Cleanup(mock.Close)
	clientCfg := *cfg
	clientCfg.UpstreamBaseURL = mock.URL()

	states := []*upstream.FreebucksInfo{
		{
			Balance: 40,
			Prices:  map[string]float64{"openai/gpt-6-luna": 5, "mimo/mimo-v2.5": 0},
			ListPrices: map[string]float64{
				"openai/gpt-6-luna": 9,
			},
		},
		{
			Balance: 12,
			Prices:  map[string]float64{"openai/gpt-6-luna": 1},
			OffPeak: map[string]upstream.FreebuffOffPeakPrice{"openai/gpt-6-luna": {
				StartHourUtc: 0, EndHourUtc: 24, Price: 1,
			}},
		},
		{
			Balance:              7,
			Prices:               map[string]float64{"mimo/mimo-v2.5": 2},
			PlanRequiredModelIDs: []string{"google/gemini-3.8-flash"},
		},
	}

	clients := make([]*upstream.Client, len(cfg.AuthTokens))
	mgrs := make([]*session.Manager, len(cfg.AuthTokens))
	for i := range clients {
		c, err := upstream.New(cfg.AuthTokens[i], &clientCfg)
		if err != nil {
			t.Fatal(err)
		}
		clients[i] = c
		mgrs[i] = session.NewManager(c)
		mgrs[i].UpdateQuotaFromProbe(&upstream.SessionState{Freebucks: states[i]})
	}
	reg := registry.New(cfg, nil)
	reg.LoadFallback()
	p, err := pool.New(cfg, clients, mgrs, reg)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestModelsDataGolden pins the models view model byte-for-byte. The
// dashboard endpoint took ~25 pool snapshots per request (six helpers each
// snapshotting, plus quotaFor snapshotting once per catalog row); collapsing
// them to one must not change a single byte of the response.
func TestModelsDataGolden(t *testing.T) {
	cfg := &config.Config{}
	reg := registry.New(&config.Config{AuthTokens: []string{"tok-0"}}, nil)
	reg.LoadFallback()
	d := New(func() *config.Config { return cfg }, goldenPool(t), reg, nil, nil)

	b, err := json.Marshal(d.modelsData())
	if err != nil {
		t.Fatalf("marshal modelsData: %v", err)
	}
	if got, want := string(b), modelsDataGolden; got != want {
		t.Errorf("modelsData changed\n got: %s\nwant: %s", got, want)
	}
}

// modelsDataGolden is filled in by running the test once against the
// pre-refactor code (see the PR description for how it was captured).
const modelsDataGolden = `{"models":[{"id":"mimo/mimo-v2.5","display_name":"MiMo 2.6 Flash","tagline":"Balanced","badges":["Images","NEW"],"price":0,"price_label":"0 Freebucks/hr","pool":"unlimited","agent":"base3-free-mimo","quota":"0 Freebucks/hr","served":true,"tiers":["limited","full"],"withdrawn":false,"plan_required":false,"efforts":["high"]},{"id":"openai/gpt-6-luna","display_name":"GPT-6 Luna","tagline":"Strong all-around","tooltip":"Runs on OpenAI flex capacity: half the token price, the same speed in our measurements, and a standard-tier backup when flex is busy.","notice":"Off-peak pricing · 0 Freebucks/hour at peak","badges":["Reasoning: high","Images","NEW"],"price":5,"price_label":"5 Freebucks/hr","list_price":9,"list_price_label":"9 Freebucks/hr","pool":"premium","agent":"base3-free-luna-6","quota":"5 Freebucks/hr","affordable":"8h","served":true,"tiers":["full","paid"],"withdrawn":false,"plan_required":false,"efforts":["low","medium","high","xhigh"]},{"id":"stealth/ox-alpha","display_name":"Ox Alpha","price":0,"pool":"unlimited","agent":"base3-free-ox-alpha","quota":"","served":false,"withdrawn":true,"replacement":"mimo/mimo-v2.5","plan_required":false,"efforts":["low","high","max"]},{"id":"stealth/space-bunny-alpha","display_name":"Space Bunny Alpha","tagline":"1M context","tooltip":"A stealth model from an anonymous provider. It may change or be withdrawn without notice.","notice":"Anonymous provider retains prompts","badges":["Reasoning: high","Images","NEW"],"price":0,"pool":"unlimited","agent":"base3-free-space-bunny-alpha","quota":"","served":true,"tiers":["limited","full"],"withdrawn":false,"plan_required":false,"efforts":["low","medium","high","xhigh","max"]},{"id":"deepseek/deepseek-v4-pro","display_name":"DeepSeek V4 Pro","price":0,"pool":"unlimited","agent":"base3-free-deepseek","quota":"","served":false,"withdrawn":true,"replacement":"mimo/mimo-v2.5","plan_required":false,"efforts":["low","high","max"]},{"id":"minimax/minimax-m3","display_name":"MiniMax M3","price":0,"pool":"unlimited","agent":"base3-free-minimax-m3","quota":"","served":false,"withdrawn":true,"replacement":"mimo/mimo-v2.5","plan_required":false,"efforts":["high"]},{"id":"openai/gpt-5.6-luna","display_name":"GPT-5.6 Luna","tagline":"Strong all-around","badges":["Reasoning: high","Images"],"price":0,"pool":"unlimited","agent":"base3-free-luna","quota":"","served":false,"withdrawn":true,"replacement":"mimo/mimo-v2.5","plan_required":false,"efforts":["low","medium","high","xhigh","max"]},{"id":"openai/gpt-6.1-sol","display_name":"GPT-6.1 Sol","tagline":"OpenAI flagship","tooltip":"OpenAI's flagship, on flex capacity with a standard-tier backup when flex is busy.","badges":["Reasoning: medium","Images","NEW"],"price":0,"pool":"unlimited","agent":"base3-free-gpt-6-1-sol","quota":"","served":false,"tiers":["full","paid"],"withdrawn":false,"plan_required":false,"efforts":["low","medium","high"]},{"id":"upstage/solar-pro4","display_name":"Solar Pro 4","tagline":"Upstage flagship","price":0,"pool":"unlimited","agent":"base3-free-solar-pro4","quota":"","served":true,"tiers":["limited","full"],"withdrawn":false,"plan_required":false},{"id":"upstage/solar-mini4","display_name":"Solar Mini 4","tagline":"Fast and light","badges":["NEW"],"price":0,"pool":"unlimited","agent":"base3-free-solar-mini4","quota":"","served":true,"tiers":["limited","full"],"withdrawn":false,"plan_required":false},{"id":"google/gemini-3.8-flash","display_name":"Gemini 3.8 Flash","tagline":"1M context","badges":["Reasoning: high","Images","NEW"],"price":0,"pool":"unlimited","agent":"base3-free-gemini-3-8-flash","quota":"","served":false,"tiers":["full","paid"],"withdrawn":false,"plan_required":true,"efforts":["high"]},{"id":"meta/muse-spark-1.3-contributor","display_name":"Muse Spark 1.3","tagline":"Falls back when busy","notice":"May use data for AI training","badges":["Reasoning: high","NEW"],"price":0,"pool":"unlimited","agent":"base3-free-muse-spark-1-3","quota":"","served":false,"tiers":["full","paid"],"withdrawn":false,"plan_required":false,"efforts":["low","medium","high"]},{"id":"meta/muse-spark-1.2-contributor","display_name":"Muse Spark 1.2","tagline":"Queue","notice":"May use data for AI training","badges":["Reasoning: high"],"price":0,"pool":"unlimited","agent":"base3-free-muse-spark","quota":"","served":false,"withdrawn":false,"plan_required":false,"efforts":["low","medium","high"]},{"id":"z-ai/glm-5.2","display_name":"GLM 5.2","tagline":"Referral reward","notice":"Unlocked via referral code","badges":["Referral only"],"price":0,"price_label":"Referral grant","pool":"referral","agent":"base3-free-glm","quota":"referral +1/day","served":false,"withdrawn":true,"replacement":"mimo/mimo-v2.5","plan_required":false},{"id":"z-ai/glm-5.3-flash","display_name":"GLM 5.3 Flash","tagline":"Deep reasoning","badges":["Reasoning: max*","Images","NEW"],"price":0,"pool":"unlimited","agent":"base3-free-glm-5-3-flash","quota":"","served":true,"tiers":["limited","full","paid"],"withdrawn":false,"plan_required":false,"efforts":["low","high","max"]},{"id":"deepseek/deepseek-v4-flash","display_name":"DeepSeek V4.1 Flash","tagline":"Smart \u0026 Fast","notice":"May use data for AI training","badges":["Reasoning: high","Images","NEW"],"price":0,"pool":"unlimited","agent":"base3-free-deepseek-flash","quota":"","served":true,"tiers":["limited","full","paid"],"withdrawn":false,"plan_required":false,"efforts":["low","high","max"]},{"id":"mimo/mimo-v2.6-pro","display_name":"MiMo 2.6 Pro","tagline":"Strong reasoning","badges":["Images","NEW"],"price":0,"pool":"premium","agent":"base3-free-mimo-2-6-pro","quota":"","served":true,"tiers":["full","paid"],"withdrawn":false,"plan_required":false},{"id":"anthropic/claude-fable-5.1","display_name":"Claude Fable 5.1","price":0,"pool":"unlimited","agent":"base2-free-fable","quota":"","served":false,"tiers":["offer"],"withdrawn":false,"plan_required":false,"efforts":["low","medium","high","xhigh","max"]}],"count":18,"agents":94}`
