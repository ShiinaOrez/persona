package assistant

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// cleanCriterionArtifacts preserves checked revisions and never accepts caller-supplied live facts.
// Network observations stay in the existing PR/deployment observation paths; registration performs no URL fetch.
func cleanCriterionArtifacts(t Todo, input []assistantwire.CriterionArtifact) ([]assistantwire.CriterionArtifact, error) {
	if len(input) > 8 {
		return nil, fmt.Errorf("artifacts: at most 8 per criterion")
	}
	out := slices.Clone(input)
	for i := range out {
		a := &out[i]
		if !a.Kind.Valid() {
			return nil, fmt.Errorf("artifacts: unknown kind")
		}
		a.Label = strings.TrimSpace(a.Label)
		if len(a.Label) > 200 || len(a.URL) > 2048 || len(a.Path) > 4096 || len(a.HeadOid) > 128 || len(a.Build) > 256 {
			return nil, fmt.Errorf("artifacts: field too long")
		}
		a.CurrentBuild, a.Stale = "", false
		a.CurrentHeadOid, a.ObservedState, a.ObservedAt, a.VersionChangedAt = "", "", "", ""
		if a.URL != "" {
			u, err := url.Parse(a.URL)
			if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
				return nil, fmt.Errorf("artifacts: safe HTTP(S) URL required")
			}
		}
		switch a.Kind {
		case assistantwire.CriterionArtifactKindPr:
			if m := ciPRURL.FindStringIndex(a.URL); m == nil || m[0] != 0 {
				return nil, fmt.Errorf("artifacts: pull-request URL required")
			}
			if a.HeadOid == "" {
				facts := slices.Clone(t.OtherPRs)
				if t.PRStatus != nil {
					facts = append(facts, *t.PRStatus)
				}
				for _, fact := range facts {
					if triageNormalizePRURL(fact.URL) == triageNormalizePRURL(a.URL) {
						a.HeadOid = fact.HeadOID
						break
					}
				}
			}
			if a.HeadOid == "" {
				return nil, fmt.Errorf("artifacts: head_oid required when no PR head has been observed")
			}
		case assistantwire.CriterionArtifactKindFile, assistantwire.CriterionArtifactKindImage:
			if !proto.NodeAbs(a.Path) || !slices.ContainsFunc(t.Agents, func(agent TodoAgent) bool { return agent.MachineID == string(a.MachineID) && agent.DismissedAt == nil }) {
				return nil, fmt.Errorf("artifacts: absolute file path on a linked computer required")
			}
		case assistantwire.CriterionArtifactKindURL:
			if a.URL == "" {
				return nil, fmt.Errorf("artifacts: URL required")
			}
		case assistantwire.CriterionArtifactKindDeploy:
			if a.HeadOid != "" && (len(a.HeadOid) != 40 || !isHex(a.HeadOid)) {
				return nil, fmt.Errorf("artifacts: checked deployment commit must be a full SHA")
			}
			a.HeadOid = strings.ToLower(a.HeadOid)
			if strings.TrimSpace(a.Build) == "" {
				return nil, fmt.Errorf("artifacts: checked deployment build required")
			}
		}
	}
	return out, nil
}
