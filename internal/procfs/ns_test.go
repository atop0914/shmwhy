package procfs

import "testing"

func TestParseNSLinkAcceptsKernelForm(t *testing.T) {
	cases := []struct {
		text string
		kind string
		ino  uint64
	}{
		{"ipc:[4026532221]", "ipc", 4026532221},
		{"net:[4026531840]", "net", 4026531840},
		{"pid_for_children:[4026531836]", "pid_for_children", 4026531836},
		{"mnt:[1]", "mnt", 1},
	}
	for _, c := range cases {
		link, err := ParseNSLink(c.text)
		if err != nil {
			t.Errorf("ParseNSLink(%q): %v", c.text, err)
			continue
		}
		if link.Text != c.text || link.Kind != c.kind || link.Inode != c.ino {
			t.Errorf("ParseNSLink(%q) = %+v, want kind %q inode %d", c.text, link, c.kind, c.ino)
		}
	}
}

func TestParseNSLinkRejectsMalformedText(t *testing.T) {
	for _, text := range []string{
		"",
		"ipc",
		"ipc:",
		"ipc:[]",
		"ipc:[abc]",
		"ipc:[-1]",
		"ipc:[+1]",
		"ipc:[ 1]",
		"ipc:[4026532221",
		"[4026532221]",
		"IPC:[4026532221]",
		"ip c:[4026532221]",
		"ipc:[99999999999999999999999]",
		"ipc:[123]x",
		"ipc:[1]:[2]",
	} {
		link, err := ParseNSLink(text)
		if err == nil {
			t.Errorf("ParseNSLink(%q) accepted malformed text: %+v", text, link)
			continue
		}
		if link.Inode != 0 || link.Kind != "" || link.Text != "" {
			t.Errorf("ParseNSLink(%q) returned a partial link %+v alongside its error", text, link)
		}
	}
}

func TestParseNSLinkRejectsZeroInode(t *testing.T) {
	link, err := ParseNSLink("ipc:[0]")
	if err == nil {
		t.Fatalf("ParseNSLink(\"ipc:[0]\") = %+v, want an error: inode 0 is not a namespace inode", link)
	}
	if link.Inode != 0 {
		t.Errorf("inode = %d, want 0 on error", link.Inode)
	}
}
