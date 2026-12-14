package workspace

import (
	"time"

	"github.com/sshctl/sshctl/internal/update"
)

// updateCheckedMsg carries the Update check's answer: the latest release's
// tag, or the error that kept it from one.
type updateCheckedMsg struct {
	latest string
	err    error
}

// startUpdateCheck takes the latest release from the last successful Update
// check (ADR-0013) and, when that is older than update.Interval, runs
// Options.Latest off the Bubble Tea loop, which answers with an
// updateCheckedMsg. Only a release build checks, and only with Latest set.
func (m *Model) startUpdateCheck() {
	latest := m.opts.Latest
	if latest == nil || !update.Checkable(m.opts.Version) {
		return
	}
	cache, err := m.opts.Catalog.UpdateCheck()
	if err == nil && cache != nil {
		m.latest = cache.Latest
		if time.Since(cache.CheckedAt) < update.Interval {
			return
		}
	}
	ch := m.ev.ch
	go func() {
		tag, err := latest()
		ch <- updateCheckedMsg{latest: tag, err: err}
	}()
}

// updateChecked takes the Update check's answer and caches it. A failure is
// silent and not cached, so the next start tries again.
func (m *Model) updateChecked(msg updateCheckedMsg) {
	if msg.err != nil {
		return
	}
	m.latest = msg.latest
	_ = m.opts.Catalog.RecordUpdateCheck(msg.latest, time.Now())
}

// newer is the latest release's tag when it is newer than this build, or "".
func (m *Model) newer() string {
	if update.Newer(m.latest, m.opts.Version) {
		return m.latest
	}
	return ""
}
