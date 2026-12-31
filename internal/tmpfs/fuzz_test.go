package tmpfs

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func FuzzParseMountInfo(f *testing.F) {
	realLine := "22 1 0:21 / /dev/shm rw,nosuid,nodev,noexec,relatime shared:12 - tmpfs shm rw,size=65536k"
	seeds := []string{
		"",
		"\n\n",
		realLine,
		realLine + "\n",
		realLine + "\r\n",
		realLine + "\n" + realLine + "\n",
		"22 1 0:21 / /dev/shm rw,nosuid - tmpfs shm rw,size=1024k\n" + realLine + "\n",
		"22 1 0:21 / /dev/shm rw,nosuid,nodev,noexec,relatime shared:12 - tmpfs shm rw,size=50%\n",
		"22 1 0:21 / /dev/shm rw,nosuid,nodev,noexec,relatime shared:12 - tmpfs shm rw,size=\n",
		"22 1 0:21 / /dev/shm rw,size=2048k - tmpfs shm rw\n",
		"22 1 0:21 / /dev/shm rw,nosuid,nodev,noexec,relatime shared:12 - tmpfs shm rw,size=65536k,size=1k\n",
		"22 1 0:21 / /dev/shm rw,nosuid\n",                           // five fields, no separator
		"22 1 0:21 /dev/shm\n",                                       // mount point in the wrong column
		"22 1 0:21 / /dev/shm rw - \n",                               // separator at index 5
		"22 1 0:21 / /dev/shm rw - tmpfs\n",                          // too few fields after -
		"22 1 0:21 / /dev/shm rw - tmpfs shm\n",                      // too few fields after -
		"22 1 0:21 / /dev/shm rw - tmpfs shm rw,size=65536k extra\n", // extra field after options
		"22 1 0:21 / /dev/shm\\040x rw - tmpfs shm rw,size=65536k\n", // escaped space in another mount
		"22 1 0:21 / /dev/shm rw - tmpfs shm rw,size=65536k\\134x\n", // escaped backslash
		"22 1 0:21 / /dev/shm\trw\t-\ttmpfs\tshm\trw,size=65536k\n",  // tabs
		realLine + "\x00\n",
		"\xff\xfe\n" + realLine + "\n",
		realLine + "\n" + strings.Repeat("9", 1<<20) + "\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, mp := range []string{"/dev/shm", ""} {
			m := ParseMountInfo(data, mp)
			m2 := ParseMountInfo(data, mp)
			if !reflect.DeepEqual(m, m2) {
				t.Fatalf("mountPoint %q: non-deterministic: %+v vs %+v", mp, m, m2)
			}
			if !m.Found {
				if !reflect.DeepEqual(m, Mount{}) {
					t.Fatalf("mountPoint %q: not found but fields are set: %+v", mp, m)
				}
				continue
			}
			if m.MountPoint != mp {
				t.Fatalf("mountPoint %q: MountPoint = %q", mp, m.MountPoint)
			}
			if m.Reason != "" {
				// A rejected matching line is Found=true with only the
				// reason: it must not keep half-parsed options.
				if m.Fstype != "" || m.Source != "" || len(m.Options) != 0 ||
					len(m.MountOptions) != 0 || m.SizeDeclared || m.DeclaredSize != "" {
					t.Fatalf("mountPoint %q: reason %q but fields kept: %+v", mp, m.Reason, m)
				}
				continue
			}
			if m.Fstype == "" {
				t.Fatalf("mountPoint %q: parsed line has no fstype: %+v", mp, m)
			}
			if len(m.MountOptions) == 0 {
				t.Fatalf("mountPoint %q: parsed line has no mount options: %+v", mp, m)
			}
			if m.DeclaredSize != "" && !m.SizeDeclared {
				t.Fatalf("mountPoint %q: declared size %q without SizeDeclared: %+v", mp, m.DeclaredSize, m)
			}
		}
	})
}

// countLines is the number of non-empty lines in data.
func countLines(data []byte) int {
	n := 0
	for _, ln := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(ln)) > 0 {
			n++
		}
	}
	return n
}
