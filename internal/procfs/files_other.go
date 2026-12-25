//go:build !linux

package procfs

// ScanFiles is only implemented on Linux: the scan reads Linux /proc magic
// links and fd metadata. It fails explicitly instead of returning an empty
// scan that would look like "no file holds anything".
func ScanFiles(_ Reader, _ string, _ FileScanBudget) FileScan {
	return FileScan{Gaps: []ScanGap{{
		Stage:  "process list",
		Reason: "file scan is only implemented on Linux",
	}}}
}
