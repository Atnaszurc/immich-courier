// Command winres writes the Windows resources embedded in the executable:
// manifest, icon and version information (file version, product name and so
// on, shown under Properties > Details and looked at by antivirus heuristics).
// It writes one rsrc_windows_<arch>.syso per architecture into the current
// directory.
//
// go generate in cmd/immich-courier runs it with the default version "dev"
// (the committed files); release builds run it again with the tag before
// compiling.
//
// It uses the coff and ico packages of github.com/akavel/rsrc, whose own
// command line cannot add a version resource.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/akavel/rsrc/binutil"
	"github.com/akavel/rsrc/coff"
	"github.com/akavel/rsrc/ico"
)

const (
	product   = "immich-courier"
	company   = "Fredrik Warfvinge"
	copyright = "Copyright (c) 2026 Fredrik Warfvinge"

	rtVersion = 16
)

func main() {
	manifest := flag.String("manifest", "winres/app.manifest", "application manifest")
	icon := flag.String("ico", "winres/app.ico", "application icon")
	version := flag.String("version", "dev", "version: dev, v1.2.3 or v1.2.3-beta.1")
	archs := flag.String("arch", "amd64,arm64", "architectures to write")
	flag.Parse()

	vi := versionInfo(*version)
	for _, arch := range strings.Split(*archs, ",") {
		if err := write("rsrc_windows_"+arch+".syso", arch, *manifest, *icon, vi); err != nil {
			log.Fatal(err)
		}
	}
}

func write(out, arch, manifestPath, iconPath string, versionInfo []byte) error {
	c := coff.NewRSRC()
	if err := c.Arch(arch); err != nil {
		return err
	}
	// IDs must increase within each resource type (see coff.AddResource).
	var lastID uint16
	newID := func() uint16 { lastID++; return lastID }

	m, err := binutil.SizedOpen(manifestPath)
	if err != nil {
		return err
	}
	defer m.Close()
	c.AddResource(coff.RT_MANIFEST, newID(), m)

	f, err := os.Open(iconPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := addIcon(c, f, newID); err != nil {
		return fmt.Errorf("%s: %w", iconPath, err)
	}

	c.AddResource(rtVersion, 1, bytes.NewReader(versionInfo))
	c.Freeze()

	// The same walk rsrc's own (internal) writer does.
	var buf bytes.Buffer
	w := binutil.Writer{W: &buf}
	binutil.Walk(c, func(v reflect.Value, path string) error {
		if binutil.Plain(v.Kind()) {
			w.WriteLE(v.Interface())
			return nil
		}
		if sr, ok := v.Interface().(binutil.SizedReader); ok {
			w.WriteFromSized(sr)
			return binutil.WALK_SKIP
		}
		return nil
	})
	if w.Err != nil {
		return w.Err
	}
	return os.WriteFile(out, buf.Bytes(), 0o644)
}

// Icon group layout, as in rsrc: RT_ICON per image plus one RT_GROUP_ICON.
type grpIconDir struct {
	ico.ICONDIR
	Entries []grpIconDirEntry
}

func (g grpIconDir) Size() int64 {
	return int64(binary.Size(g.ICONDIR) + len(g.Entries)*binary.Size(g.Entries[0]))
}

type grpIconDirEntry struct {
	ico.IconDirEntryCommon
	ID uint16
}

func addIcon(c *coff.Coff, f *os.File, newID func() uint16) error {
	icons, err := ico.DecodeHeaders(f)
	if err != nil {
		return err
	}
	if len(icons) == 0 {
		return fmt.Errorf("no images in icon")
	}
	group := grpIconDir{ICONDIR: ico.ICONDIR{Type: 1, Count: uint16(len(icons))}}
	gid := newID()
	for _, icon := range icons {
		id := newID()
		c.AddResource(coff.RT_ICON, id, io.NewSectionReader(f, int64(icon.ImageOffset), int64(icon.BytesInRes)))
		group.Entries = append(group.Entries, grpIconDirEntry{icon.IconDirEntryCommon, id})
	}
	c.AddResource(coff.RT_GROUP_ICON, gid, group)
	return nil
}

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(-.+)?$`)

// parseVersion turns a tag into the four numbers of a Windows file version
// and the text shown next to it. "dev" and anything unparsable is 0.0.0.0.
func parseVersion(v string) (nums [4]uint16, text string, prerelease bool) {
	m := versionRE.FindStringSubmatch(v)
	if m == nil {
		return nums, v, true
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.ParseUint(m[i+1], 10, 16)
		if err != nil {
			return [4]uint16{}, v, true
		}
		nums[i] = uint16(n)
	}
	return nums, strings.TrimPrefix(v, "v"), m[4] != ""
}

// versionInfo builds a VS_VERSIONINFO resource: fixed file info, an
// en-US/Unicode string table and the matching translation entry.
func versionInfo(version string) []byte {
	nums, text, pre := parseVersion(version)
	ms := uint32(nums[0])<<16 | uint32(nums[1])
	ls := uint32(nums[2])<<16 | uint32(nums[3])
	var flags uint32
	if pre {
		flags = 0x2 // VS_FF_PRERELEASE
	}
	fixed := le32(
		0xFEEF04BD, // signature
		0x00010000, // structure version
		ms, ls,     // file version
		ms, ls, // product version
		0x3F, // flags mask
		flags,
		0x00040004, // VOS_NT_WINDOWS32
		0x1,        // VFT_APP
		0, 0, 0,    // subtype, date
	)

	strs := [][2]string{
		{"CompanyName", company},
		{"FileDescription", product},
		{"FileVersion", text},
		{"InternalName", product},
		{"LegalCopyright", copyright},
		{"OriginalFilename", product + ".exe"},
		{"ProductName", product},
		{"ProductVersion", text},
	}
	var strings_ [][]byte
	for _, kv := range strs {
		val := utf16z(kv[1])
		strings_ = append(strings_, node(kv[0], val, uint16(len(val)/2), 1, nil))
	}
	table := node("040904B0", nil, 0, 1, strings_)
	sfi := node("StringFileInfo", nil, 0, 1, [][]byte{table})
	translation := node("Translation", le16(0x0409, 0x04B0), 4, 0, nil)
	vfi := node("VarFileInfo", nil, 0, 1, [][]byte{translation})

	return node("VS_VERSION_INFO", fixed, uint16(len(fixed)), 0, [][]byte{sfi, vfi})
}

// node writes one version resource block: wLength, wValueLength, wType,
// the key, the value and the children, each starting on a 4-byte boundary.
// wLength covers everything but the padding after the block's own end.
func node(key string, value []byte, valueLen, typ uint16, children [][]byte) []byte {
	b := make([]byte, 6)
	b = append(b, utf16z(key)...)
	b = pad4(b)
	b = append(b, value...)
	for _, c := range children {
		b = pad4(b)
		b = append(b, c...)
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], valueLen)
	binary.LittleEndian.PutUint16(b[4:], typ)
	return b
}

func pad4(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func utf16z(s string) []byte {
	u := append(utf16.Encode([]rune(s)), 0)
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	return b
}

func le16(vs ...uint16) []byte {
	b := make([]byte, 2*len(vs))
	for i, v := range vs {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return b
}

func le32(vs ...uint32) []byte {
	b := make([]byte, 4*len(vs))
	for i, v := range vs {
		binary.LittleEndian.PutUint32(b[4*i:], v)
	}
	return b
}
