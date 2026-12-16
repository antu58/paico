package main

import "golang.org/x/sys/unix"

func darwinProcess(p *unix.KinfoProc) processInfo {
	return processInfo{
		parent: int(p.Eproc.Ppid),
		group:  int(p.Eproc.Pgid),
		start:  uint64(p.Proc.P_starttime.Nano()),
	}
}

func processSnapshot() map[int]processInfo {
	rows, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	result := make(map[int]processInfo, len(rows))
	for i := range rows {
		result[int(rows[i].Proc.P_pid)] = darwinProcess(&rows[i])
	}
	return result
}

func lookupProcess(pid int) (processInfo, bool) {
	row, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(row.Proc.P_pid) != pid {
		return processInfo{}, false
	}
	return darwinProcess(row), true
}
