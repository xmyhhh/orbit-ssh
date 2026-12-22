package app

import (
	"errors"
	"math"
)

const (
	mcpMetricsDefaultProcessLimit = 10
	mcpMetricsMaxProcessLimit     = 50
)

// mcpMetricsSummary returns a compact, token-friendly monitoring snapshot for
// MCP clients. It reuses Monitor so sampling, warnings and issues stay
// consistent with the desktop UI, but omits the high-volume network, disk I/O
// and thermal arrays and limits the process list.
func (a *App) mcpMetricsSummary(sessionID string, processLimit int) (map[string]any, error) {
	if sessionID == "" {
		return nil, errors.New("session_id 不能为空")
	}
	if err := a.mcpSessionAccess(sessionID); err != nil {
		return nil, err
	}
	metrics, err := a.Monitor(sessionID)
	if err != nil {
		return nil, err
	}
	return buildMCPMetricsSummary(metrics, processLimit), nil
}

func buildMCPMetricsSummary(metrics Metrics, processLimit int) map[string]any {
	limit := mcpMetricsProcessLimit(processLimit)
	total := metrics.ProcessTotal
	if total < len(metrics.Processes) {
		// ProcessTotal can be missing on restricted shells; never report fewer
		// processes than were actually sampled.
		total = len(metrics.Processes)
	}
	shown := min(len(metrics.Processes), limit)
	processes := make([]map[string]any, 0, shown)
	for _, process := range metrics.Processes[:shown] {
		processes = append(processes, map[string]any{
			"pid":            process.PID,
			"user":           process.User,
			"state":          process.State,
			"cpuPercent":     process.CPU,
			"memoryPercent":  process.MemoryPercent,
			"memoryBytes":    process.Memory,
			"elapsedSeconds": process.Elapsed,
			"command":        redactSecrets(process.Command),
		})
	}

	disks := make([]map[string]any, 0, len(metrics.Disks))
	for _, disk := range metrics.Disks {
		disks = append(disks, map[string]any{
			"filesystem":     disk.Filesystem,
			"mount":          disk.Mount,
			"totalBytes":     disk.Total,
			"usedBytes":      disk.Used,
			"availableBytes": disk.Available,
			"usedPercent":    roundMetric(disk.UsedPercent),
		})
	}

	warnings := metrics.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	issues := metrics.Issues
	if issues == nil {
		issues = map[string]string{}
	}

	return map[string]any{
		"sampledAt": metrics.SampledAt,
		"host": map[string]any{
			"hostname":      metrics.Hostname,
			"system":        metrics.System,
			"uptimeSeconds": roundMetric(metrics.Uptime),
			"cores":         metrics.Cores,
		},
		"cpu": map[string]any{
			"percent":     metrics.CPUPercent,
			"loadAverage": metrics.Load,
		},
		"memory": map[string]any{
			"totalBytes":     metrics.MemoryTotal,
			"usedBytes":      metrics.MemoryUsed,
			"availableBytes": metrics.MemoryAvailable,
			"usedPercent":    percentageUsed(metrics.MemoryUsed, metrics.MemoryTotal),
		},
		"swap": map[string]any{
			"totalBytes":  metrics.SwapTotal,
			"usedBytes":   metrics.SwapUsed,
			"usedPercent": percentageUsed(metrics.SwapUsed, metrics.SwapTotal),
		},
		"disks":        disks,
		"processes":    processes,
		"processTotal": total,
		"processLimit": limit,
		"processCount": shown,
		"truncated":    total > shown,
		"warnings":     warnings,
		"issues":       issues,
	}
}

func mcpMetricsProcessLimit(processLimit int) int {
	switch {
	case processLimit <= 0:
		return mcpMetricsDefaultProcessLimit
	case processLimit > mcpMetricsMaxProcessLimit:
		return mcpMetricsMaxProcessLimit
	default:
		return processLimit
	}
}

func percentageUsed(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return roundMetric(float64(used) * 100 / float64(total))
}

// roundMetric keeps one decimal place: enough detail for a compact summary,
// while avoiding long floating-point tails in JSON output.
func roundMetric(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return math.Round(value*10) / 10
}
