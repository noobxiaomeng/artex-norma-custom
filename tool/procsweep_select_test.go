package tool

import (
	"slices"
	"testing"
	"time"
)

// Synthetic process tables: no real process is touched.

var sweepT0 = time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)

func ts(sec int) time.Time { return sweepT0.Add(time.Duration(sec) * time.Second) }

func createdFrom(m map[uint32]time.Time) func(uint32) (time.Time, bool) {
	return func(pid uint32) (time.Time, bool) {
		c, ok := m[pid]
		return c, ok
	}
}

func sorted(p []uint32) []uint32 { slices.Sort(p); return p }

// The 2026-11-17 failure mode: the root PID collides with the stale PPID of a
// long-running system process. That process predates the root and must not be
// selected, even though its PPID points at the root.
func TestSweepSkipsStalePPIDSystemProcess(t *testing.T) {
	root := sweepRoot{pid: 100, created: ts(1000), ended: ts(1010)}
	procs := map[uint32]procEntry{
		500: {ppid: 100, image: "csrss.exe"},   // stale PPID, boot-time
		501: {ppid: 100, image: "someapp.exe"}, // stale PPID, older than root
		600: {ppid: 100, image: "python.exe"},  // real orphan
	}
	created := createdFrom(map[uint32]time.Time{500: ts(0), 501: ts(10), 600: ts(1005)})
	got := sorted(selectSweepVictims(root, procs, created, 1))
	if !slices.Equal(got, []uint32{600}) {
		t.Fatalf("want [600], got %v", got)
	}
}

func TestSweepSkipsProtectedImageEvenIfYoung(t *testing.T) {
	root := sweepRoot{pid: 100, created: ts(1000)}
	procs := map[uint32]procEntry{
		100: {ppid: 4, image: "bash.exe"},
		700: {ppid: 100, image: "explorer.exe"},
		701: {ppid: 100, image: "C:\\Windows\\System32\\svchost.exe"},
		702: {ppid: 100, image: "node.exe"},
	}
	created := createdFrom(map[uint32]time.Time{100: ts(1000), 700: ts(1001), 701: ts(1001), 702: ts(1001)})
	got := sorted(selectSweepVictims(root, procs, created, 1))
	if !slices.Equal(got, []uint32{702}) {
		t.Fatalf("want [702], got %v", got)
	}
}

func TestSweepSkipsUnverifiableCreationTime(t *testing.T) {
	root := sweepRoot{pid: 100, created: ts(1000), ended: ts(1010)}
	procs := map[uint32]procEntry{800: {ppid: 100, image: "python.exe"}}
	got := selectSweepVictims(root, procs, createdFrom(nil), 1)
	if len(got) != 0 {
		t.Fatalf("unverifiable process must be skipped, got %v", got)
	}
}

func TestSweepNoopWhenRootBirthUnknown(t *testing.T) {
	root := sweepRoot{pid: 100, ended: ts(1010)} // created zero
	procs := map[uint32]procEntry{600: {ppid: 100, image: "python.exe"}}
	created := createdFrom(map[uint32]time.Time{600: ts(1005)})
	if got := selectSweepVictims(root, procs, created, 1); len(got) != 0 {
		t.Fatalf("unknown root birth must select nothing, got %v", got)
	}
}

func TestSweepNoopWhenLiveRootPIDRecycled(t *testing.T) {
	root := sweepRoot{pid: 100, created: ts(1000)}
	procs := map[uint32]procEntry{
		100: {ppid: 4, image: "notepad.exe"},
		601: {ppid: 100, image: "python.exe"},
	}
	created := createdFrom(map[uint32]time.Time{100: ts(2000), 601: ts(2001)})
	if got := selectSweepVictims(root, procs, created, 1); len(got) != 0 {
		t.Fatalf("recycled root must select nothing, got %v", got)
	}
}

func TestSweepSkipsChildrenBornAfterRootEnded(t *testing.T) {
	root := sweepRoot{pid: 100, created: ts(1000), ended: ts(1010)}
	procs := map[uint32]procEntry{
		600: {ppid: 100, image: "python.exe"},
		602: {ppid: 100, image: "python.exe"},
	}
	created := createdFrom(map[uint32]time.Time{600: ts(1005), 602: ts(1100)})
	got := sorted(selectSweepVictims(root, procs, created, 1))
	if !slices.Equal(got, []uint32{600}) {
		t.Fatalf("want [600], got %v", got)
	}
}

// Grandchildren are followed only through verified children, and a stale
// grandchild (older than its claimed parent) is rejected at its own level.
func TestSweepWalksVerifiedChainOnly(t *testing.T) {
	root := sweepRoot{pid: 100, created: ts(1000), ended: ts(1010)}
	procs := map[uint32]procEntry{
		600: {ppid: 100, image: "bash.exe"},
		610: {ppid: 600, image: "python.exe"},   // real grandchild
		611: {ppid: 600, image: "winlogon.exe"}, // protected
		612: {ppid: 600, image: "tool.exe"},     // older than 600: stale
		500: {ppid: 100, image: "old.exe"},      // stale child
		510: {ppid: 500, image: "x.exe"},        // under a rejected node: never reached
	}
	created := createdFrom(map[uint32]time.Time{
		600: ts(1002), 610: ts(1003), 611: ts(1003), 612: ts(900),
		500: ts(5), 510: ts(1004),
	})
	got := sorted(selectSweepVictims(root, procs, created, 1))
	if !slices.Equal(got, []uint32{600, 610}) {
		t.Fatalf("want [600 610], got %v", got)
	}
}

func TestSweepSkipsSelf(t *testing.T) {
	root := sweepRoot{pid: 100, created: ts(1000)}
	procs := map[uint32]procEntry{
		100: {ppid: 4, image: "bash.exe"},
		42:  {ppid: 100, image: "anything.exe"},
	}
	created := createdFrom(map[uint32]time.Time{100: ts(1000), 42: ts(1001)})
	if got := selectSweepVictims(root, procs, created, 42); len(got) != 0 {
		t.Fatalf("self must be skipped, got %v", got)
	}
}

func TestSweepKillModeDefaultsOff(t *testing.T) {
	t.Setenv("NORMA_PROCSWEEP_MODE", "")
	if sweepKillEnabled() {
		t.Fatal("default must be log-only")
	}
	t.Setenv("NORMA_PROCSWEEP_MODE", "Kill")
	if !sweepKillEnabled() {
		t.Fatal("kill mode should enable")
	}
}

func TestBaseNameAndProtected(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Windows\System32\CSRSS.EXE`: "csrss",
		"/usr/bin/python":               "python",
		"node.exe":                      "node",
	} {
		if got := baseName(in); got != want {
			t.Errorf("baseName(%q)=%q want %q", in, got, want)
		}
	}
	if !isProtectedImage(`C:\Windows\explorer.exe`) || isProtectedImage("python.exe") {
		t.Fatal("protected list mismatch")
	}
}
