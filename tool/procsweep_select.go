package tool

import (
	"os"
	"strings"
	"time"
)

// Platform-independent decision logic for the orphan sweep, kept free of OS
// calls so it can be tested against synthetic process tables.
//
// Background (2026-11-17 audit): Windows never rewrites a process's parent PID
// when the parent exits, and PIDs are recycled. A "children of PID X" lookup
// therefore also returns long-lived processes whose original parent merely
// had the same PID — system processes such as csrss/winlogon included. Every
// candidate must prove it was born from the tracked tree, not just point at it.

// procEntry is one row of a process snapshot.
type procEntry struct {
	ppid  uint32
	image string // executable file name as reported by the snapshot
}

// sweepRoot describes a tracked root process.
type sweepRoot struct {
	pid     uint32
	created time.Time // kernel creation time; zero = unknown
	ended   time.Time // wall time the root exited; zero = maybe running
}

// endGrace absorbs skew between Go wall time (root.ended) and kernel creation times.
const endGrace = 2 * time.Second

// protectedImages are never terminated by the sweep regardless of lineage.
var protectedImages = map[string]bool{
	"system": true, "registry": true, "smss": true, "csrss": true,
	"wininit": true, "winlogon": true, "services": true, "lsass": true,
	"lsaiso": true, "svchost": true, "fontdrvhost": true, "dwm": true,
	"explorer": true, "sihost": true, "taskhostw": true, "ctfmon": true,
	"spoolsv": true, "runtimebroker": true, "searchhost": true,
	"startmenuexperiencehost": true, "shellexperiencehost": true,
	"textinputhost": true, "memory compression": true, "secure system": true,
	"artex": true, "postgres": true, "pg_ctl": true,
}

// isProtectedImage reports whether an image name is on the never-terminate list.
func isProtectedImage(image string) bool {
	return protectedImages[baseName(image)]
}

// baseName lower-cases a path's final element and drops ".exe" so msys ps
// names and Windows image names compare equal.
func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(p), ".exe")
}

// selectSweepVictims returns the PIDs under root that may be terminated.
// A candidate qualifies only if every check passes:
//   - root lineage is verifiable (known creation time; a live root still
//     carries that creation time, i.e. its PID was not recycled);
//   - the candidate's creation time is readable and not earlier than its
//     parent's (a real child is always born after its parent; an older
//     process pointing at the PID is a stale-PPID stranger);
//   - for an exited root, the candidate was born before the root ended;
//   - it is not self and not a protected system image.
func selectSweepVictims(root sweepRoot, procs map[uint32]procEntry, created func(uint32) (time.Time, bool), self uint32) []uint32 {
	if root.created.IsZero() {
		return nil // cannot prove lineage without the root's birth time
	}
	if _, alive := procs[root.pid]; alive {
		c, ok := created(root.pid)
		if !ok || !c.Equal(root.created) {
			return nil // PID now belongs to a different process
		}
	}
	children := make(map[uint32][]uint32, len(procs))
	for pid, e := range procs {
		if pid != e.ppid {
			children[e.ppid] = append(children[e.ppid], pid)
		}
	}
	var cutoff time.Time
	if !root.ended.IsZero() {
		cutoff = root.ended.Add(endGrace)
	}
	var out []uint32
	seen := map[uint32]bool{root.pid: true}
	var walk func(parent uint32, parentBorn time.Time)
	walk = func(parent uint32, parentBorn time.Time) {
		for _, c := range children[parent] {
			if seen[c] {
				continue
			}
			seen[c] = true
			if c == self || isProtectedImage(procs[c].image) {
				continue
			}
			born, ok := created(c)
			if !ok || born.Before(parentBorn) {
				continue // unverifiable, or a stale-PPID process older than its "parent"
			}
			if !cutoff.IsZero() && born.After(cutoff) {
				continue // born after the root exited: child of a PID-reusing impostor
			}
			out = append(out, c)
			walk(c, born)
		}
	}
	walk(root.pid, root.created)
	return out
}

// sweepKillEnabled reports whether the sweep may terminate processes. Default
// is log-only; set NORMA_PROCSWEEP_MODE=kill to enable termination.
func sweepKillEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("NORMA_PROCSWEEP_MODE")), "kill")
}
