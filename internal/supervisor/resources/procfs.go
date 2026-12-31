package resources

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const linuxClockTicksPerSecond = 100

type procStatEntry struct {
	pid      int
	ppid     int
	pgrp     int
	cpuTicks uint64
}

// SampleProcessTree walks procRoot (normally "/proc") to compute aggregate
// PSS memory (falling back to VmRSS), process count, and cumulative CPU time
// for rootPID and all its descendants / process group members.
func SampleProcessTree(procRoot string, rootPID, pgid int, now time.Time) (Usage, error) {
	if procRoot == "" {
		procRoot = "/proc"
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return Usage{}, err
	}

	byPID := make(map[int]procStatEntry, len(entries))
	children := make(map[int][]int)

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		st, ok := parseProcStat(filepath.Join(procRoot, e.Name(), "stat"), pid)
		if !ok {
			continue
		}
		byPID[pid] = st
		children[st.ppid] = append(children[st.ppid], pid)
	}

	seen := make(map[int]struct{})
	var queue []int
	if rootPID > 0 {
		if _, ok := byPID[rootPID]; ok {
			seen[rootPID] = struct{}{}
			queue = append(queue, rootPID)
		}
	}
	if pgid > 0 {
		for pid, st := range byPID {
			if st.pgrp == pgid {
				if _, ok := seen[pid]; !ok {
					seen[pid] = struct{}{}
					queue = append(queue, pid)
				}
			}
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if _, ok := seen[ch]; !ok {
				seen[ch] = struct{}{}
				queue = append(queue, ch)
			}
		}
	}

	var totalBytes int64
	var totalTicks uint64
	for pid := range seen {
		st := byPID[pid]
		totalTicks += st.cpuTicks
		totalBytes += readProcMemoryBytes(procRoot, pid)
	}

	cpuDur := time.Duration(totalTicks) * time.Second / linuxClockTicksPerSecond
	return Usage{
		MemoryBytes: totalBytes,
		Pids:        len(seen),
		CPU:         cpuDur,
		SampledAt:   now,
	}, nil
}

func parseProcStat(path string, pid int) (procStatEntry, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return procStatEntry{}, false
	}
	s := string(raw)
	closeParen := strings.LastIndexByte(s, ')')
	if closeParen < 0 || closeParen+2 >= len(s) {
		return procStatEntry{}, false
	}
	fields := strings.Fields(s[closeParen+2:])
	// fields[0]=state, [1]=ppid, [2]=pgrp, ..., [11]=utime, [12]=stime
	if len(fields) < 13 {
		return procStatEntry{}, false
	}
	ppid, err1 := strconv.Atoi(fields[1])
	pgrp, err2 := strconv.Atoi(fields[2])
	utime, err3 := strconv.ParseUint(fields[11], 10, 64)
	stime, err4 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return procStatEntry{}, false
	}
	return procStatEntry{
		pid:      pid,
		ppid:     ppid,
		pgrp:     pgrp,
		cpuTicks: utime + stime,
	}, true
}

func readProcMemoryBytes(procRoot string, pid int) int64 {
	pidDir := filepath.Join(procRoot, strconv.Itoa(pid))
	if kb, ok := parseKeyKB(filepath.Join(pidDir, "smaps_rollup"), "Pss:"); ok {
		return kb * 1024
	}
	if kb, ok := parseKeyKB(filepath.Join(pidDir, "status"), "VmRSS:"); ok {
		return kb * 1024
	}
	return 0
}

func parseKeyKB(path, prefix string) (int64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, prefix) {
			fields := strings.Fields(line[len(prefix):])
			if len(fields) >= 1 {
				v, err := strconv.ParseInt(fields[0], 10, 64)
				if err == nil {
					return v, true
				}
			}
		}
	}
	return 0, false
}
