// Package collab implements Persona's two-dimensional multi-agent collaboration architecture (#18605):
//
//  1. Virtual collaboration groups projected into the first-class Messages surface (#18109, contributes.messaging
//     source "collab"), orchestrated per run by Run.policy: linear handoff and chaired roundtable (Phase 1) and the
//     parallel heterogeneous review panel (Phase 2, Engine.RunReviewPanel with an injected ReviewRunner). debate and
//     pipeline remain policy kernel stubs.
//  2. An independent formal organizational and OKR graph (OrgNode, ReportingEdge, Objective, KeyResult) enforcing
//     single-administrative-parent acyclicity per cycle and linked many-to-many with Groups, assistant.leaders, and
//     executable todos without implicit chat visibility or automatic task acceptance.
//
// The organization / OKR graph (organization, department, direction, team and position nodes, reporting edges,
// objectives and key results; org.go) is EXPERIMENTAL and FROZEN as of Phase 2: it keeps its Phase 1 behaviour and
// tests, gains no new kinds or features, and is not part of default work dispatch. Run scheduling, review seats and
// task routing never read it (org_freeze_test.go holds that), so it cannot turn into a role-splitting layer in front of
// the Agents that do the work. Unfreezing it needs its own issue and design.
//
//persona:layer application
package collab

import "errors"

// Sentinel errors returned by collab store, org graph, orchestration state machine, and messaging adapter operations.
var (
	ErrNotFound                 = errors.New("collab: entity not found")
	ErrDuplicateEntity          = errors.New("collab: duplicate entity")
	ErrInvalidInput             = errors.New("collab: invalid input")
	ErrInvalidPolicy            = errors.New("collab: invalid or unsupported run policy")
	ErrInvalidTransition        = errors.New("collab: invalid run state transition")
	ErrNotGroupMember           = errors.New("collab: participant is not a member of the group")
	ErrUnauthorizedSpeaker      = errors.New("collab: participant does not hold authorization for this action")
	ErrStaleTurnPermit          = errors.New("collab: stale or mismatched single-turn permit")
	ErrGuardrailTripped         = errors.New("collab: run stopped by safety guardrail")
	ErrSelfReportingEdge        = errors.New("collab: org node cannot report to itself")
	ErrDuplicateReportingParent = errors.New("collab: org node already has an active reporting parent in this cycle")
	ErrCycleDetected            = errors.New("collab: edge creates a cycle in the organization graph")
)
