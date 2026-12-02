package upgrade

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
)

//go:embed hub-preflight.json
var publishedHubPolicy []byte

// PublishedHubPolicy is the release's explicit requirements. A format-only declaration also opts in to
// proving write compatibility after a database cutover without declaring another migration.
func PublishedHubPolicy() (json.RawMessage, error) {
	p, err := ParseHubPolicy(publishedHubPolicy)
	if err != nil || !p.Declared() {
		return nil, err
	}
	if err := p.checkMigrations(HubMigrationRegistry()); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(publishedHubPolicy), nil
}

const preflightFormat = 1
const preflightLimit = 64 << 10

// HubPolicy is an opt-in declaration from a pinned build. Its zero value needs no inventories or subprocess.
type HubPolicy struct{ rules hubPolicyWire }

type hubPolicyWire struct {
	Format             int                 `json:"format"`
	HubFrom            int64               `json:"hub_from_generation,omitempty"`
	ManagerFrom        int64               `json:"manager_from_generation,omitempty"`
	Extensions         bool                `json:"extensions,omitempty"`
	RequiredCapability map[string][]string `json:"extension_capabilities,omitempty"`
	Client             clientRule          `json:"client,omitempty"`
	Retired            []retiredRule       `json:"retired,omitempty"`
	Config             []configRule        `json:"config,omitempty"`
}

type clientRule struct {
	MinAppBuild       int  `json:"min_app_build,omitempty"`
	MinClientProtocol int  `json:"min_client_protocol,omitempty"`
	CheckClientFloor  bool `json:"check_client_hub_floor,omitempty"`
}

type retiredRule struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Path      string `json:"config_path"`
	Extension string `json:"extension,omitempty"`
	Warn      bool   `json:"warning,omitempty"`
}

type configRule struct {
	Path       string `json:"path"`
	MinVersion int    `json:"min_version,omitempty"` // omitted: the key itself is incompatible
	Warn       bool   `json:"warning,omitempty"`
}

func ParseHubPolicy(raw []byte) (HubPolicy, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("{}")) {
		return HubPolicy{}, nil
	}
	var rules hubPolicyWire
	if err := decodePreflight(raw, &rules); err != nil {
		return HubPolicy{}, err
	}
	p := HubPolicy{rules}
	if (rules.Format != preflightFormat && (rules.Format != 0 || !p.Empty())) ||
		rules.HubFrom < 0 || rules.ManagerFrom < 0 || rules.Client.MinAppBuild < 0 || rules.Client.MinClientProtocol < 0 {
		return HubPolicy{}, errors.New("invalid Hub preflight declaration")
	}
	for _, ref := range rules.Retired {
		if (ref.Kind != "api" && ref.Kind != "mcp") || ref.Name == "" || ref.Path == "" ||
			(ref.Extension != "" && !extension.ValidID(ref.Extension)) {
			return HubPolicy{}, errors.New("invalid retired API or MCP reference")
		}
	}
	for _, rule := range rules.Config {
		if rule.Path == "" || rule.MinVersion < 0 {
			return HubPolicy{}, errors.New("invalid configuration requirement")
		}
	}
	for id, capabilities := range rules.RequiredCapability {
		if !extension.ValidID(id) || len(capabilities) == 0 {
			return HubPolicy{}, errors.New("invalid extension capability requirement")
		}
	}
	return p, nil
}

// Declared reports whether the release opted in to the candidate preflight protocol.
func (p HubPolicy) Declared() bool { return p.rules.Format == preflightFormat }

func (p HubPolicy) Empty() bool {
	return p.rules.HubFrom == 0 && p.rules.ManagerFrom == 0 && !p.ReadsExtensions() && !p.ReadsClients() && len(p.rules.Retired) == 0 && len(p.rules.Config) == 0
}

func (p HubPolicy) WithClientFloors(app, protocol int) HubPolicy {
	p.rules.Client.MinAppBuild = max(p.rules.Client.MinAppBuild, app)
	p.rules.Client.MinClientProtocol = max(p.rules.Client.MinClientProtocol, protocol)
	return p
}

func (p HubPolicy) MigrationGenerations() (hubFrom, managerFrom int64) {
	return p.rules.HubFrom, p.rules.ManagerFrom
}

// HubMigrationRegistry is the release composition point for Hub and built-in Manager migrations. Each new unit
// also declares its predecessor in hub-preflight.json and its supported generations in db.CurrentCompatibility.
func HubMigrationRegistry() Registry { return Registry{} }

func (p HubPolicy) checkMigrations(registry Registry) error {
	for _, ref := range []struct {
		track db.MigrationTrack
		from  int64
	}{{db.HubMigrationTrack(), p.rules.HubFrom}, {db.ManagerMigrationTrack(), p.rules.ManagerFrom}} {
		if ref.from != 0 && !slices.ContainsFunc(registry.units, func(u MigrationUnit) bool {
			return u.migration.Track == ref.track && u.migration.FromGeneration == ref.from && u.RequiresStoppedBackup()
		}) {
			return errors.New("candidate declares a database migration it cannot execute")
		}
	}
	return nil
}

func (p HubPolicy) ReadsClients() bool { return p.rules.Client != (clientRule{}) }

func (p HubPolicy) ReadsExtensions() bool {
	if p.rules.Extensions || len(p.rules.RequiredCapability) != 0 {
		return true
	}
	for _, ref := range p.rules.Retired {
		if ref.Extension != "" {
			return true
		}
	}
	return false
}

func (p HubPolicy) ReadsHubConfig() bool {
	if len(p.rules.Config) != 0 {
		return true
	}
	for _, ref := range p.rules.Retired {
		if ref.Extension == "" {
			return true
		}
	}
	return false
}

func decodePreflight(raw []byte, into any) error {
	if len(raw) > preflightLimit || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
		return errors.New("invalid Hub preflight object")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("invalid Hub preflight JSON")
	}
	return nil
}
