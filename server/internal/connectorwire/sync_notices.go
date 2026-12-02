package connectorwire

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"
)

// SyncNoticeLevel is the urgency of an alert about a source outage.
type SyncNoticeLevel string

const (
	SyncNoticeImportant SyncNoticeLevel = "P1"
	SyncNoticeUrgent    SyncNoticeLevel = "P0"

	SyncNoticePrefix   = "source_sync_"
	SyncNoticeLifetime = 24 * time.Hour
	syncNoticeCooldown = 12 * time.Hour
)

// SyncNotice names a durable notification receipt. The opaque ID is safe to send
// to the hub. Receipt times are also the cooldown timestamps in the source row.
type SyncNotice struct {
	Incident SyncIncident
	Level    SyncNoticeLevel
	At       time.Time
}

func (n SyncNotice) ID() string {
	return n.key() + "_" + n.At.UTC().Truncate(time.Microsecond).Format("20060102T150405.000000Z")
}

func (n SyncNotice) RelatedKey() string { return n.key() }

func (n SyncNotice) key() string {
	key := string(n.Incident.Category) + "\x00" + n.Incident.Source + "\x00" + string(n.Incident.Health.Subject) + "\x00" + string(n.Level)
	sum := sha256.Sum256([]byte(key))
	return SyncNoticePrefix + hex.EncodeToString(sum[:16])
}

// SyncNotices groups stage observations by source and account/binding. Any
// overlapping failures of one source count as one outage until it recovers.
// Reserve updates the receipt fields in the supplied records. An owner must
// commit those fields and the newly queued notifications in a single transaction.
// With reserve off it returns only previously queued notices that remain current.
func SyncNotices(incidents []SyncIncident, now time.Time, reserve bool) []SyncNotice {
	type group struct {
		category SyncCategory
		source   string
		subject  SyncSubject
	}
	bySource := make(map[group][]int)
	for i, incident := range incidents {
		key := group{incident.Category, incident.Source, incident.Health.Subject}
		bySource[key] = append(bySource[key], i)
	}
	var notices []SyncNotice
	for _, indexes := range bySource {
		var first, p0, p1 time.Time
		for _, i := range indexes {
			incident := incidents[i]
			h := incident.Health
			first = earlierSyncTime(first, incident.activeSince())
			if h.LastP0At.After(p0) {
				p0 = h.LastP0At
			}
			if h.LastP1At.After(p1) {
				p1 = h.LastP1At
			}
		}
		for _, level := range []SyncNoticeLevel{SyncNoticeImportant, SyncNoticeUrgent} {
			last := p1
			if level == SyncNoticeUrgent {
				last = p0
			}
			var candidate *SyncIncident
			for _, i := range indexes {
				incident := &incidents[i]
				if incident.noticeDue(now, level) && (candidate == nil || incident.Health.State == SyncReconnect) {
					candidate = incident
				}
			}
			if candidate == nil {
				continue
			}
			already := !last.IsZero() && (first.IsZero() || !last.Before(first))
			if reserve && !already && now.Sub(last) >= syncNoticeCooldown {
				for _, j := range indexes {
					if level == SyncNoticeImportant {
						incidents[j].Health.LastP1At = now
					} else {
						incidents[j].Health.LastP0At = now
					}
				}
				notices = append(notices, SyncNotice{Incident: *candidate, Level: level, At: now})
			} else if !reserve && already && now.Sub(last) <= SyncNoticeLifetime {
				notices = append(notices, SyncNotice{Incident: *candidate, Level: level, At: last})
			}
		}
	}
	slices.SortFunc(notices, func(a, b SyncNotice) int {
		return cmp.Or(cmp.Compare(b.Level, a.Level), cmp.Compare(a.ID(), b.ID()))
	})
	return notices
}

func (i SyncIncident) noticeDue(now time.Time, level SyncNoticeLevel) bool {
	h := i.Health
	if !h.AlertableAt(now) {
		return false
	}
	if level == SyncNoticeImportant {
		return !h.FailureSince.IsZero() && now.Sub(h.FailureSince) >= time.Hour
	}
	return i.BlocksInbox && (h.State == SyncReconnect || !i.InboxSince.IsZero() && now.Sub(i.InboxSince) >= 24*time.Hour)
}

// SyncOutageStart carries an outage's start across changes of stage as long as
// there was no complete recovery. The source owner calls it on each committed
// transition, under the same write lock as the observations.
func SyncOutageStart(before, after []SyncIncident) time.Time {
	var now time.Time
	for _, incident := range after {
		now = earlierSyncTime(now, incident.activeSince())
	}
	if now.IsZero() {
		return now
	}
	for _, incident := range before {
		now = earlierSyncTime(now, incident.activeSince())
	}
	return now
}

func (i SyncIncident) activeSince() time.Time {
	if !i.Health.ActiveFailure() {
		return time.Time{}
	}
	return earlierSyncTime(i.OutageSince, i.Health.FailureSince)
}

func earlierSyncTime(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}
