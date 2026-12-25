//go:build linux

package procfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// ScanFiles walks <proc>/<pid>/maps and <proc>/<pid>/fd for every listed
// process and returns the raw file-level observations under devshm. ENOENT
// on a process, fd directory, fd link or stat is normal churn (the object
// vanished between listing and reading) and is counted, not reported as a
// gap. Any other read failure becomes a ScanGap. Hitting a budget stops the
// walk and sets BudgetHit; it is never a silent truncation.
func ScanFiles(r Reader, devshm string, budget FileScanBudget) FileScan {
	maxProcs, maxFDs := budget.limits()
	scan := FileScan{}
	pids, err := r.PIDs()
	if err != nil {
		scan.Gaps = append(scan.Gaps, ScanGap{Stage: "process list", Reason: err.Error()})
		return scan
	}
	scan.ProcsSeen = len(pids)

	fdBudgetHit := false
	for i, pid := range pids {
		if i >= maxProcs {
			scan.BudgetHit = fmt.Sprintf("process budget reached: scanned %d of %d processes (limit %d)", scan.ProcsScanned, len(pids), maxProcs)
			break
		}
		scan.ProcsScanned++

		// maps: a vanished process is churn and the fd directory would be
		// gone with it, so skip the rest of this pid.
		data, err := r.Maps(pid)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				scan.ProcsVanished++
				continue
			}
			scan.Gaps = append(scan.Gaps, ScanGap{PID: pid, Stage: "maps", Reason: err.Error()})
		} else {
			refs, bad := ParseDevShmMaps(pid, data, devshm)
			scan.Maps = append(scan.Maps, refs...)
			scan.MapsMalformed += bad
		}

		dir := filepath.Join(r.Proc, strconv.Itoa(pid), "fd")
		ents, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				scan.FDDirsGone++
				continue
			}
			scan.Gaps = append(scan.Gaps, ScanGap{PID: pid, Stage: "fd directory", Reason: err.Error()})
			continue
		}

		for _, ent := range ents {
			if scan.FDsSeen >= maxFDs {
				scan.BudgetHit = fmt.Sprintf("fd budget reached: stopped after %d file descriptors (limit %d)", scan.FDsSeen, maxFDs)
				fdBudgetHit = true
				break
			}
			fd, err := strconv.Atoi(ent.Name())
			if err != nil || fd < 0 {
				scan.Gaps = append(scan.Gaps, ScanGap{PID: pid, Stage: "fd directory", Reason: fmt.Sprintf("unexpected entry %q in fd directory", ent.Name())})
				continue
			}
			scan.FDsSeen++
			link := filepath.Join(dir, ent.Name())
			target, err := os.Readlink(link)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					scan.FDsVanished++
					continue
				}
				scan.Gaps = append(scan.Gaps, ScanGap{PID: pid, Stage: "fd link", Reason: err.Error()})
				continue
			}
			if !UnderDir(target, devshm) {
				continue
			}
			// stat(2) follows the magic link to the open file itself. This
			// still reports dev/ino/uid/size after the file was unlinked
			// (nlink becomes 0).
			info, err := os.Stat(link)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					scan.FDsVanished++
					continue
				}
				scan.Gaps = append(scan.Gaps, ScanGap{PID: pid, Stage: "fd stat", Reason: err.Error()})
				continue
			}
			kind := kindOf(info.Mode())
			if kind != KindRegular {
				continue
			}
			ino, dev, uid, nlink, err := entryMeta(info)
			if err != nil {
				scan.Gaps = append(scan.Gaps, ScanGap{PID: pid, Stage: "fd stat", Reason: err.Error()})
				continue
			}
			var size uint64
			if info.Size() > 0 {
				size = uint64(info.Size())
			}
			scan.FDs = append(scan.FDs, FDLink{
				PID:    pid,
				FD:     fd,
				Target: target,
				Kind:   kind,
				Dev:    dev,
				Ino:    ino,
				UID:    uid,
				Nlink:  nlink,
				Size:   size,
			})
		}
		if fdBudgetHit {
			break
		}
	}
	return scan
}
