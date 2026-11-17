//go:build windows

package tool

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Orphan reaping via process-tree snapshot. Job objects are the textbook answer
// but are unusable on hosts that already confine every process to a job that
// forbids joining another (AssignProcessToJobObject → ACCESS_DENIED — observed
// machine-wide on the ARTEX host, including Explorer-spawned processes). The
// sweep instead walks the toolhelp32 snapshot: descendants keep pointing at
// their (possibly dead) parent PID, which identifies the tree even after the
// root exited — that is exactly the leak ARTEX hits when a worker's one-shot
// `bash -c "python srv & …"` exits and leaves the server behind.

// rootProc records one spawned root process for the Cleanup sweep.
type rootProc struct {
	pid     int
	created time.Time // kernel-reported creation time (zero if unavailable)
	ended   time.Time // wall time when the root exited; zero = maybe running
}

// ftTime converts a kernel FILETIME to a comparable time.Time.
func ftTime(ft windows.Filetime) time.Time {
	return time.Unix(0, ft.Nanoseconds()).UTC()
}

// newRootRecord captures the creation time used later to detect PID reuse.
func newRootRecord(pid int) *rootProc {
	r := &rootProc{pid: pid}
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)); err == nil {
		var c, e, k, u windows.Filetime
		if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err == nil {
			r.created = ftTime(c)
		}
		_ = windows.CloseHandle(h)
	}
	return r
}

// listProcs snapshots all processes as pid → ppid.
func listProcs() map[uint32]uint32 {
	procs := map[uint32]uint32{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return procs
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	if err := windows.Process32First(snap, &e); err != nil {
		return procs
	}
	for {
		procs[e.ProcessID] = e.ParentProcessID
		if err := windows.Process32Next(snap, &e); err != nil {
			return procs
		}
	}
}

// procCreationTime returns when a live pid was created.
func procCreationTime(pid uint32) (time.Time, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(h)
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return time.Time{}, false
	}
	return ftTime(c), true
}

// terminatePid force-terminates a process, ignoring errors (best effort).
func terminatePid(pid uint32) {
	if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid); err == nil {
		_ = windows.TerminateProcess(h, 1)
		_ = windows.CloseHandle(h)
	}
}

// sweepRootDescendants kills every live process under root. Two guards keep a
// recycled root PID from dragging in unrelated processes:
//   - a live root whose creation time no longer matches is an impostor: skip;
//   - children of a dead root count as ours only when created before the root's
//     recorded end (true orphans), not after (children of a PID-reusing impostor).
func sweepRootDescendants(root *rootProc) {
	procs := listProcs()
	children := make(map[uint32][]uint32, len(procs))
	for pid, ppid := range procs {
		children[ppid] = append(children[ppid], pid)
	}
	if _, alive := procs[uint32(root.pid)]; alive {
		if c, ok := procCreationTime(uint32(root.pid)); !ok || (!root.created.IsZero() && !c.Equal(root.created)) {
			return // PID now belongs to a different process
		}
	}
	// Grace for clock skew between kernel creation times and Go wall time.
	cutoff := root.ended.Add(2 * time.Second)
	var kill []uint32
	var walk func(pid uint32, isRoot bool)
	walk = func(pid uint32, isRoot bool) {
		for _, child := range children[pid] {
			if child == uint32(pid) {
				continue
			}
			if !isRoot && !root.ended.IsZero() {
				if c, ok := procCreationTime(child); ok && c.After(cutoff) {
					continue // born after the root exited: belongs to a reused PID
				}
			}
			kill = append(kill, child)
			walk(child, false)
		}
	}
	walk(uint32(root.pid), true)
	for _, pid := range kill {
		terminatePid(pid)
	}
}

// killFromDescFile parses one wrapper dump (see descWrapper) and terminates the
// dumped descendants that are still alive. The wrapper records its mspace pid on
// line 2, so the walk stays in msys pid space where both msys and native children
// hang directly off the wrapper — the Windows PPID chain is unusable for msys
// background children (a short-lived spawn helper breaks it by design). Each
// candidate's image name is verified before the kill to bound the PID-reuse
// blast radius to same-named binaries.
func killFromDescFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 3 {
		return 0
	}
	wp, err := strconv.Atoi(strings.TrimSpace(lines[1]))
	if err != nil {
		return 0
	}
	type prow struct {
		pid, ppid, win int
		image          string
	}
	var rows []prow
	for _, ln := range lines[2:] {
		f := strings.Fields(ln)
		if len(f) < 8 { // PID PPID PGID WINPID TTY UID STIME COMMAND…
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		ppid, e2 := strconv.Atoi(f[1])
		win, e3 := strconv.Atoi(f[3])
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		rows = append(rows, prow{pid: pid, ppid: ppid, win: win, image: strings.Join(f[7:], " ")})
	}
	children := make(map[int][]int, len(rows))
	for _, r := range rows {
		children[r.ppid] = append(children[r.ppid], r.pid)
	}
	descendant := make(map[int]bool, len(rows))
	var walk func(pid int)
	walk = func(pid int) {
		for _, c := range children[pid] {
			if !descendant[c] {
				descendant[c] = true
				walk(c)
			}
		}
	}
	walk(wp)
	killed := 0
	for _, r := range rows {
		if r.pid == wp || r.win <= 0 || !descendant[r.pid] {
			continue
		}
		if terminateVerified(uint32(r.win), r.image) {
			killed++
		}
	}
	return killed
}

// terminateVerified force-terminates pid after checking its image still matches
// the name the dump recorded. Unverifiable processes (query failed but open
// succeeded) are treated as matches: the false-negative cost is a leaked stray,
// the false-positive cost is killing an unrelated reused PID.
func terminateVerified(pid uint32, psImage string) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return false // already gone
	}
	defer windows.CloseHandle(h)
	if base := baseName(psImage); base != "" {
		var buf [261]uint16
		n := uint32(len(buf))
		if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err == nil {
			if baseName(windows.UTF16ToString(buf[:n])) != base {
				return false // PID reused by a different binary
			}
		}
	}
	return windows.TerminateProcess(h, 1) == nil
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	// msys ps strips ".exe"; Windows images keep it — compare extension-agnostic.
	return strings.ToLower(strings.TrimSuffix(p, ".exe"))
}

// killDescFileStrays sweeps every wrapper dump in the session dir.
func (m *Manager) killDescFileStrays() int {
	files, err := filepath.Glob(filepath.Join(m.dir, "*.desc"))
	if err != nil {
		return 0
	}
	n := 0
	for _, f := range files {
		n += killFromDescFile(f)
	}
	return n
}
