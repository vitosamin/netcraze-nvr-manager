// Package sysinfo reads Linux /proc and /sys files used by the resource monitor.
package sysinfo

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type CPUStat struct {
	Total uint64
	Idle  uint64
}

func ReadCPU() (CPUStat, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return CPUStat{}, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		var vals []uint64
		for _, s := range fields[1:] {
			v, _ := strconv.ParseUint(s, 10, 64)
			vals = append(vals, v)
		}
		if len(vals) < 4 {
			return CPUStat{}, errors.New("/proc/stat: короткая строка cpu")
		}
		// user nice system idle iowait irq softirq steal [guest guest_nice]
		// guest time is already included in user/nice, so do not add it again.
		n := len(vals)
		if n > 8 {
			n = 8
		}
		var total uint64
		for i := 0; i < n; i++ {
			total += vals[i]
		}
		idle := vals[3]
		if len(vals) > 4 {
			idle += vals[4]
		}
		return CPUStat{Total: total, Idle: idle}, nil
	}
	return CPUStat{}, errors.New("/proc/stat: строка cpu не найдена")
}

func CPUPercent(prev, cur CPUStat) float64 {
	if cur.Total <= prev.Total {
		return 0
	}
	total := float64(cur.Total - prev.Total)
	idle := float64(0)
	if cur.Idle > prev.Idle {
		idle = float64(cur.Idle - prev.Idle)
	}
	p := (1 - idle/total) * 100
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	return p
}

type MemStat struct {
	Total     uint64
	Available uint64
}

func ReadMem() (MemStat, error) {
	raw, err := readMeminfo()
	if err != nil {
		return MemStat{}, err
	}
	total, ok := raw["MemTotal"]
	if !ok {
		return MemStat{}, errors.New("MemTotal не найдена")
	}
	avail, ok := raw["MemAvailable"]
	if !ok {
		avail = raw["MemFree"] + raw["Buffers"] + raw["Cached"]
	}
	if avail > total {
		avail = total
	}
	return MemStat{Total: total, Available: avail}, nil
}

func readMeminfo() (map[string]uint64, error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		out[key] = v * 1024
	}
	return out, sc.Err()
}

func ReadNetwork() (rx, tx uint64, err error) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		name := strings.TrimSpace(line[:colon])
		if name == "lo" {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		if len(fields) < 9 {
			continue
		}
		r, err1 := strconv.ParseUint(fields[0], 10, 64)
		t, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 == nil && err2 == nil {
			rx += r
			tx += t
		}
	}
	return rx, tx, sc.Err()
}

func ReadLoad() (l1, l5, l15 float64) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0
	}
	fields := strings.Fields(string(b))
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(fields[0], 64)
	l5, _ = strconv.ParseFloat(fields[1], 64)
	l15, _ = strconv.ParseFloat(fields[2], 64)
	return
}

func ReadUptime() float64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return v
}

func NumCPU() int {
	n := 0
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 1
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if len(name) > 3 && strings.HasPrefix(name, "cpu") {
			if _, err := strconv.Atoi(name[3:]); err == nil {
				n++
			}
		}
	}
	if n < 1 {
		return 1
	}
	return n
}

// ReadTemperature returns the highest plausible reading from thermal zones
// and hwmon sensors, plus a short source label. Some routers have no sensors;
// that is not an error.
func ReadTemperature() (celsius float64, source string, ok bool) {
	type reading struct {
		value float64
		label string
	}
	var best *reading
	consider := func(value float64, label string) {
		if value <= 0 || value > 150 {
			return
		}
		if best == nil || value > best.value {
			best = &reading{value: value, label: label}
		}
	}
	if matches, _ := filepath.Glob("/sys/class/thermal/thermal_zone*"); len(matches) > 0 {
		for _, dir := range matches {
			b, err := os.ReadFile(filepath.Join(dir, "temp"))
			if err != nil {
				continue
			}
			v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
			if err != nil {
				continue
			}
			label := filepath.Base(dir)
			if t, err := os.ReadFile(filepath.Join(dir, "type")); err == nil {
				label = strings.TrimSpace(string(t))
			}
			consider(v/1000, label)
		}
	}
	if matches, _ := filepath.Glob("/sys/class/hwmon/hwmon*"); len(matches) > 0 {
		for _, dir := range matches {
			nameBytes, _ := os.ReadFile(filepath.Join(dir, "name"))
			name := strings.TrimSpace(string(nameBytes))
			inputs, _ := filepath.Glob(filepath.Join(dir, "temp*_input"))
			for _, input := range inputs {
				b, err := os.ReadFile(input)
				if err != nil {
					continue
				}
				v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
				if err != nil {
					continue
				}
				label := filepath.Base(input)
				if name != "" {
					label = name + "/" + label
				}
				consider(v/1000, label)
			}
		}
	}
	if best == nil {
		return 0, "", false
	}
	return best.value, best.label, true
}

func ReadProcessIO(pid int) (writeBytes uint64, err error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/io", pid))
	if err != nil {
		return 0, err
	}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && fields[0] == "write_bytes:" {
			return strconv.ParseUint(fields[1], 10, 64)
		}
	}
	return 0, errors.New("write_bytes не найден")
}

func ReadProcessCPUTicks(pid int) (uint64, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	// The process name is in parentheses and may contain spaces.
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 || end+2 >= len(b) {
		return 0, errors.New("некорректный /proc/stat")
	}
	fields := strings.Fields(string(b[end+2:]))
	// After comm: state(0) ppid(1) pgrp(2) session(3) tty_nr(4) tpgid(5)
	// flags(6) minflt(7) cminflt(8) majflt(9) cmajflt(10) utime(11) stime(12)
	if len(fields) < 13 {
		return 0, errors.New("короткая строка /proc/stat")
	}
	ut, err1 := strconv.ParseUint(fields[11], 10, 64)
	st, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, errors.New("некорректные utime/stime")
	}
	return ut + st, nil
}
