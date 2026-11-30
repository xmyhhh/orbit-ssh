package app

import (
	"strings"
	"testing"
)

func TestMCPMetricsSummaryProcessLimits(t *testing.T) {
	processes := make([]ProcessMetric, 60)
	for i := range processes {
		processes[i] = ProcessMetric{PID: i + 1, User: "root", CPU: float64(i), Command: "worker"}
	}
	metrics := Metrics{Processes: processes, ProcessTotal: len(processes)}

	cases := []struct {
		name      string
		requested int
		wantLimit int
		wantShown int
	}{
		{name: "default when zero", requested: 0, wantLimit: 10, wantShown: 10},
		{name: "default when negative", requested: -5, wantLimit: 10, wantShown: 10},
		{name: "small value", requested: 3, wantLimit: 3, wantShown: 3},
		{name: "at maximum", requested: 50, wantLimit: 50, wantShown: 50},
		{name: "above maximum is capped", requested: 500, wantLimit: 50, wantShown: 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary := buildMCPMetricsSummary(metrics, tc.requested)
			if got := summary["processLimit"]; got != tc.wantLimit {
				t.Fatalf("processLimit = %v, want %d", got, tc.wantLimit)
			}
			if got := summary["processCount"]; got != tc.wantShown {
				t.Fatalf("processCount = %v, want %d", got, tc.wantShown)
			}
			if got := summary["processTotal"]; got != len(processes) {
				t.Fatalf("processTotal = %v, want %d", got, len(processes))
			}
			if got := summary["truncated"]; got != true {
				t.Fatalf("truncated = %v, want true", got)
			}
			list, ok := summary["processes"].([]map[string]any)
			if !ok {
				t.Fatalf("processes has type %T, want []map[string]any", summary["processes"])
			}
			if len(list) != tc.wantShown {
				t.Fatalf("len(processes) = %d, want %d", len(list), tc.wantShown)
			}
		})
	}
}

func TestMCPMetricsSummaryProcessTruncation(t *testing.T) {
	cases := []struct {
		name      string
		processes int
		total     int
		requested int
		wantShown int
		wantTotal int
		wantTrunc bool
	}{
		{name: "all processes fit", processes: 3, total: 3, requested: 0, wantShown: 3, wantTotal: 3, wantTrunc: false},
		{name: "limit smaller than list", processes: 12, total: 20, requested: 10, wantShown: 10, wantTotal: 20, wantTrunc: true},
		{name: "missing total falls back to sampled count", processes: 12, total: 0, requested: 20, wantShown: 12, wantTotal: 12, wantTrunc: false},
		{name: "more sampled rows than shown", processes: 30, total: 0, requested: 10, wantShown: 10, wantTotal: 30, wantTrunc: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			processes := make([]ProcessMetric, tc.processes)
			for i := range processes {
				processes[i] = ProcessMetric{PID: i + 1}
			}
			summary := buildMCPMetricsSummary(Metrics{Processes: processes, ProcessTotal: tc.total}, tc.requested)
			if got := summary["processCount"]; got != tc.wantShown {
				t.Fatalf("processCount = %v, want %d", got, tc.wantShown)
			}
			if got := summary["processTotal"]; got != tc.wantTotal {
				t.Fatalf("processTotal = %v, want %d", got, tc.wantTotal)
			}
			if got := summary["truncated"]; got != tc.wantTrunc {
				t.Fatalf("truncated = %v, want %v", got, tc.wantTrunc)
			}
		})
	}
}

func TestMCPMetricsSummaryCompactFields(t *testing.T) {
	cpuPercent := 42.5
	metrics := Metrics{
		SampledAt:       1234567890,
		Hostname:        "test-host",
		System:          "Linux 6.8",
		Uptime:          100.26,
		Cores:           2,
		CPUPercent:      &cpuPercent,
		Load:            []float64{0.1, 0.2, 0.3},
		MemoryTotal:     1000,
		MemoryUsed:      250,
		MemoryAvailable: 750,
		SwapTotal:       200,
		SwapUsed:        50,
		Disks: []DiskMetric{{
			Filesystem: "/dev/sda1", Mount: "/", Total: 1000, Used: 255, Available: 745, UsedPercent: 25.5,
		}},
		Processes: []ProcessMetric{{
			PID: 42, User: "root", State: "R", CPU: 12.3, MemoryPercent: 4.5, Memory: 2048, Elapsed: 99, Command: "nginx: worker",
		}},
		ProcessTotal: 100,
		Warnings:     []string{"limited data"},
		Issues:       map[string]string{"NETWORK": "无法读取网卡"},
		Networks:     []NetworkMetric{{Interface: "eth0", RxBytes: 123, TxBytes: 456}},
		DiskIO:       []DiskIOMetric{{Device: "sda", ReadBytes: 789}},
		Thermals:     []ThermalMetric{{Zone: "cpu", Celsius: 55}},
	}

	summary := buildMCPMetricsSummary(metrics, 1)
	for _, key := range []string{"networks", "diskIo", "thermals"} {
		if _, exists := summary[key]; exists {
			t.Fatalf("summary should omit %q", key)
		}
	}

	host, ok := summary["host"].(map[string]any)
	if !ok {
		t.Fatalf("host has type %T", summary["host"])
	}
	if host["hostname"] != "test-host" || host["system"] != "Linux 6.8" {
		t.Fatalf("unexpected host fields: %#v", host)
	}
	if host["cores"] != 2 {
		t.Fatalf("cores = %v, want 2", host["cores"])
	}
	if host["uptimeSeconds"] != 100.3 {
		t.Fatalf("uptimeSeconds = %v, want 100.3", host["uptimeSeconds"])
	}

	cpu, ok := summary["cpu"].(map[string]any)
	if !ok {
		t.Fatalf("cpu has type %T", summary["cpu"])
	}
	if value, ok := cpu["percent"].(*float64); !ok || value == nil || *value != cpuPercent {
		t.Fatalf("cpu percent = %#v", cpu["percent"])
	}
	load, ok := cpu["loadAverage"].([]float64)
	if !ok || len(load) != 3 || load[0] != 0.1 {
		t.Fatalf("loadAverage = %#v", cpu["loadAverage"])
	}

	memory, ok := summary["memory"].(map[string]any)
	if !ok {
		t.Fatalf("memory has type %T", summary["memory"])
	}
	if memory["totalBytes"] != uint64(1000) || memory["usedPercent"] != 25.0 {
		t.Fatalf("unexpected memory summary: %#v", memory)
	}
	swap, ok := summary["swap"].(map[string]any)
	if !ok {
		t.Fatalf("swap has type %T", summary["swap"])
	}
	if swap["usedBytes"] != uint64(50) || swap["usedPercent"] != 25.0 {
		t.Fatalf("unexpected swap summary: %#v", swap)
	}

	disks, ok := summary["disks"].([]map[string]any)
	if !ok || len(disks) != 1 {
		t.Fatalf("disks = %#v", summary["disks"])
	}
	if disks[0]["mount"] != "/" || disks[0]["usedPercent"] != 25.5 {
		t.Fatalf("unexpected disk summary: %#v", disks[0])
	}

	processes, ok := summary["processes"].([]map[string]any)
	if !ok || len(processes) != 1 {
		t.Fatalf("processes = %#v", summary["processes"])
	}
	if processes[0]["pid"] != 42 || processes[0]["cpuPercent"] != 12.3 || processes[0]["memoryBytes"] != uint64(2048) {
		t.Fatalf("unexpected process summary: %#v", processes[0])
	}

	if warnings, ok := summary["warnings"].([]string); !ok || len(warnings) != 1 || warnings[0] != "limited data" {
		t.Fatalf("warnings = %#v", summary["warnings"])
	}
	if issues, ok := summary["issues"].(map[string]string); !ok || issues["NETWORK"] == "" {
		t.Fatalf("issues = %#v", summary["issues"])
	}
}

func TestMCPMetricsSummaryEmptyMetrics(t *testing.T) {
	summary := buildMCPMetricsSummary(Metrics{}, 0)
	if got := summary["processTotal"]; got != 0 {
		t.Fatalf("processTotal = %v, want 0", got)
	}
	if got := summary["truncated"]; got != false {
		t.Fatalf("truncated = %v, want false", got)
	}
	processes, ok := summary["processes"].([]map[string]any)
	if !ok || processes == nil || len(processes) != 0 {
		t.Fatalf("processes = %#v, want a non-nil empty slice", summary["processes"])
	}
	disks, ok := summary["disks"].([]map[string]any)
	if !ok || disks == nil || len(disks) != 0 {
		t.Fatalf("disks = %#v, want a non-nil empty slice", summary["disks"])
	}
	warnings, ok := summary["warnings"].([]string)
	if !ok || warnings == nil || len(warnings) != 0 {
		t.Fatalf("warnings = %#v, want a non-nil empty slice", summary["warnings"])
	}
	issues, ok := summary["issues"].(map[string]string)
	if !ok || issues == nil || len(issues) != 0 {
		t.Fatalf("issues = %#v, want a non-nil empty map", summary["issues"])
	}
}

func TestMCPMetricsSummaryRequiresSessionID(t *testing.T) {
	a := &App{}
	if _, err := a.mcpMetricsSummary("", 10); err == nil || !strings.Contains(err.Error(), "session_id") {
		t.Fatalf("mcpMetricsSummary(\"\", 10) error = %v, want session_id error", err)
	}
}
