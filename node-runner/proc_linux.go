package main

import (
	"os"
	"strconv"
	"strings"
)

func processSnapshot() map[int]processInfo {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	result := make(map[int]processInfo)
	for _, entry := range entries {
		if pid, err := strconv.Atoi(entry.Name()); err == nil {
			if info, ok := lookupProcess(pid); ok {
				result[pid] = info
			}
		}
	}
	return result
}

func lookupProcess(pid int) (processInfo, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return processInfo{}, false
	}
	// comm may contain spaces, newlines and ')'. Fields after its final
	// delimiter start at state (3); ppid, pgrp and starttime are 4, 5, 22.
	line := string(data)
	end := strings.LastIndexByte(line, ')')
	fields := strings.Fields(line[end+1:])
	if end < 0 || len(fields) < 20 || fields[0] == "Z" {
		return processInfo{}, false
	}
	parent, e1 := strconv.Atoi(fields[1])
	group, e2 := strconv.Atoi(fields[2])
	start, e3 := strconv.ParseUint(fields[19], 10, 64)
	return processInfo{parent, group, start}, e1 == nil && e2 == nil && e3 == nil
}
