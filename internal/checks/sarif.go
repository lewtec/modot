package checks

import (
	"fmt"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"
)

// FirstSARIFRun parses SARIF bytes and returns the first run, or (nil, nil)
// when the report has no runs.
func FirstSARIFRun(data []byte) (*sarif.Run, error) {
	report, err := sarif.FromBytes(data)
	if err != nil {
		return nil, fmt.Errorf("parse sarif output: %w", err)
	}
	if len(report.Runs) == 0 {
		return nil, nil
	}
	return report.Runs[0], nil
}

// BundleRuns builds a single SARIF 2.1.0 report from per-tool runs (nil entries
// skipped). Order of runs matches the argument order.
func BundleRuns(runs ...*sarif.Run) (*sarif.Report, error) {
	report := sarif.NewReport()
	for _, run := range runs {
		if run != nil {
			report.AddRun(run)
		}
	}
	return report, nil
}

// StringPtr returns a pointer to s (for SARIF optional string fields).
func StringPtr(s string) *string {
	return &s
}
