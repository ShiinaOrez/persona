package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Each alias of a channel reads "<runtime> · <channel>" in the launcher pickers that list one row per launcher (an
// iPhone's native picker reads display_name only); its ID, which selection and presets use, is unchanged and not shown.
func TestChannelAliasTitleNamesRuntimeAndChannel(t *testing.T) {
	s, f := scopeService(t)
	f.launcherList = []proto.Launcher{{Name: "claude"}}
	var mux http.Handler = s
	ctx := context.Background()
	body := strings.Replace(testChannel, `{"base_url"`, `{"display_name":"Team Gateway","base_url"`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 200 {
		t.Fatal(code, raw)
	}
	want := map[string]string{"gw-claude": "Claude Code · Team Gateway", "gw-codex": "Codex · Team Gateway", "gw-omp": "Oh My Pi · Team Gateway"}
	for _, l := range s.storedLaunchers(ctx) {
		if got := channelAliasTitle(l); got != want[l.Name] {
			t.Errorf("%s: %q, want %q", l.Name, got, want[l.Name])
		}
		if strings.Contains(channelAliasTitle(l), l.Name) {
			t.Errorf("%s: title shows the launcher ID", l.Name)
		}
	}
	code, raw := launcherCall(t, mux, "GET", "/api/v1/machines/server/launchers?purpose=assistant", "")
	if code != 200 {
		t.Fatal(code, raw)
	}
	var out struct {
		Launchers []struct {
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		} `json:"launchers"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, l := range out.Launchers {
		if w, ok := want[l.Name]; ok {
			seen++
			if l.DisplayName != w {
				t.Errorf("picker row %s: %q, want %q", l.Name, l.DisplayName, w)
			}
		}
	}
	if seen == 0 {
		t.Fatalf("no channel alias in the picker: %s", raw)
	}
}

func TestChannelAliasTitleFallsBackToTheChannelName(t *testing.T) {
	l := storedLauncher{channelAlias: "gw"}
	l.Name, l.Agent = "gw-codex", "codex"
	if got := channelAliasTitle(l); got != "Codex · gw" {
		t.Fatalf("no display name: %q", got)
	}
	l.Agent = "newcli"
	if got := channelAliasTitle(l); got != "newcli · gw" {
		t.Fatalf("unknown runtime: %q", got)
	}
	l.Kind, l.DisplayName = "api", "Team Gateway"
	if got := channelAliasTitle(l); got != "Team Gateway" {
		t.Fatalf("direct API: %q", got)
	}
}
