//go:build !windows

package tool

import "time"

// Off Windows the sweep is a no-op: cleanup keeps relying on the process-group
// / treeKill paths. The types exist so Manager call sites stay unconditional.

type rootProc struct {
	pid     int
	created time.Time
	ended   time.Time
}

func newRootRecord(pid int) *rootProc { return &rootProc{pid: pid} }

func sweepRootDescendants(*rootProc) {}

func (m *Manager) killDescFileStrays() int { return 0 }
