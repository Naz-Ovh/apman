package squashfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotSquashfs            = errors.New("squashfs: bad magic")
	ErrUnsupportedCompression = errors.New("squashfs: unsupported compression")
)

type FS struct {
	r                             *io.SectionReader
	used, inodes, dirs, fragments uint64
	block                         uint32
	compression                   uint16
	root                          uint64
	mu                            sync.Mutex
	cache                         map[uint64]metaBlock
}

func Open(r io.ReaderAt, offset int64) (*FS, error) {
	if offset < 0 {
		return nil, fmt.Errorf("squashfs: invalid offset")
	}
	s := io.NewSectionReader(r, offset, 1<<62)
	b := make([]byte, 96)
	if _, e := s.ReadAt(b, 0); e != nil {
		return nil, e
	}
	u16 := func(i int) uint16 { return binary.LittleEndian.Uint16(b[i:]) }
	u32 := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
	u64 := func(i int) uint64 { return binary.LittleEndian.Uint64(b[i:]) }
	if u32(0) != 0x73717368 {
		return nil, ErrNotSquashfs
	}
	if u16(28) != 4 || u16(30) != 0 {
		return nil, fmt.Errorf("squashfs: unsupported version")
	}
	log := u16(22)
	block := u32(12)
	if log > 20 || log < 12 || block != uint32(1)<<log {
		return nil, fmt.Errorf("squashfs: invalid block size")
	}
	f := &FS{r: s, used: u64(40), inodes: u64(64), dirs: u64(72), fragments: u64(80), block: block, compression: u16(20), root: u64(32), cache: make(map[uint64]metaBlock)}
	if f.used < 96 || f.used > 1<<62 || f.inodes >= f.used || f.dirs >= f.used {
		return nil, fmt.Errorf("squashfs: invalid superblock")
	}
	if f.compression != 1 && f.compression != 4 && f.compression != 6 {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedCompression, f.Compression())
	}
	return f, nil
}
func (f *FS) Compression() string {
	switch f.compression {
	case 1:
		return "gzip"
	case 2:
		return "lzma"
	case 3:
		return "lzo"
	case 4:
		return "xz"
	case 5:
		return "lz4"
	case 6:
		return "zstd"
	}
	return fmt.Sprintf("%d", f.compression)
}

var _ fs.FS = (*FS)(nil)
var _ fs.ReadDirFS = (*FS)(nil)
var _ fs.ReadFileFS = (*FS)(nil)
var _ fs.StatFS = (*FS)(nil)
var _ fs.ReadLinkFS = (*FS)(nil)

type node struct {
	typ               uint16
	mode              fs.FileMode
	mtime             uint32
	size              uint64
	start             uint64
	fragment, fragOff uint32
	blocks            []uint32
	dirStart          uint32
	dirOff            uint16
	target            string
}
type info struct {
	name string
	n    *node
}

func (i info) Name() string { return i.name }
func (i info) Size() int64 {
	if i.n.mode.IsDir() {
		return 0
	}
	return int64(i.n.size)
}
func (i info) Mode() fs.FileMode  { return i.n.mode }
func (i info) ModTime() time.Time { return time.Unix(int64(i.n.mtime), 0) }
func (i info) IsDir() bool        { return i.n.mode.IsDir() }
func (i info) Sys() any           { return nil }

type entry struct {
	info info
	ref  uint64
}

func (e entry) Name() string               { return e.info.Name() }
func (e entry) IsDir() bool                { return e.info.IsDir() }
func (e entry) Type() fs.FileMode          { return e.info.Mode().Type() }
func (e entry) Info() (fs.FileInfo, error) { return e.info, nil }
func (f *FS) resolve(name string, follow bool) (*node, error) {
	if !fs.ValidPath(name) {
		return nil, fs.ErrInvalid
	}
	parts := strings.Split(name, "/")
	if name == "." {
		parts = nil
	}
	stack := []string{}
	links := 0
	for len(parts) > 0 {
		p := parts[0]
		parts = parts[1:]
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		cur, e := f.walk(stack)
		if e != nil {
			return nil, e
		}
		if !cur.mode.IsDir() {
			return nil, fs.ErrNotExist
		}
		entries, e := f.list(cur)
		if e != nil {
			return nil, e
		}
		var found *entry
		for i := range entries {
			if entries[i].Name() == p {
				found = &entries[i]
				break
			}
		}
		if found == nil {
			return nil, fs.ErrNotExist
		}
		n := found.info.n
		if n.mode&fs.ModeSymlink != 0 && (follow || len(parts) > 0) {
			links++
			if links > 40 {
				return nil, errors.New("too many levels of symbolic links")
			}
			if strings.HasPrefix(n.target, "/") {
				stack = nil
			}
			parts = append(strings.Split(n.target, "/"), parts...)
			continue
		}
		stack = append(stack, p)
	}
	return f.walk(stack)
}
func (f *FS) walk(parts []string) (*node, error) {
	n, e := f.inode(f.root)
	if e != nil {
		return nil, e
	}
	for _, p := range parts {
		if !n.mode.IsDir() {
			return nil, fs.ErrNotExist
		}
		list, e := f.list(n)
		if e != nil {
			return nil, e
		}
		var next *node
		for _, ent := range list {
			if ent.Name() == p {
				next = ent.info.n
				break
			}
		}
		if next == nil {
			return nil, fs.ErrNotExist
		}
		n = next
	}
	return n, nil
}
func perr(op, name string, e error) error {
	if e == nil {
		return nil
	}
	return &fs.PathError{Op: op, Path: name, Err: e}
}
func (f *FS) Stat(name string) (fs.FileInfo, error) {
	n, e := f.resolve(name, true)
	if e != nil {
		return nil, perr("stat", name, e)
	}
	return info{path.Base(name), n}, nil
}
func (f *FS) Lstat(name string) (fs.FileInfo, error) {
	n, e := f.resolve(name, false)
	if e != nil {
		return nil, perr("lstat", name, e)
	}
	return info{path.Base(name), n}, nil
}
func (f *FS) ReadLink(name string) (string, error) {
	n, e := f.resolve(name, false)
	if e == nil && n.mode&fs.ModeSymlink == 0 {
		e = fs.ErrInvalid
	}
	if e != nil {
		return "", perr("readlink", name, e)
	}
	return n.target, nil
}
func (f *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	n, e := f.resolve(name, true)
	if e == nil && !n.mode.IsDir() {
		e = fs.ErrInvalid
	}
	if e != nil {
		return nil, perr("readdir", name, e)
	}
	list, e := f.list(n)
	if e != nil {
		return nil, perr("readdir", name, e)
	}
	out := make([]fs.DirEntry, len(list))
	for i := range list {
		out[i] = list[i]
	}
	return out, nil
}
func (f *FS) ReadFile(name string) ([]byte, error) {
	n, e := f.resolve(name, true)
	if e == nil && !n.mode.IsRegular() {
		e = fs.ErrInvalid
	}
	if e != nil {
		return nil, perr("readfile", name, e)
	}
	if n.size > 1<<31-1 {
		return nil, perr("readfile", name, errors.New("squashfs: file too large to read into memory"))
	}
	b, e := f.data(n)
	return b, perr("readfile", name, e)
}
func (f *FS) Open(name string) (fs.File, error) {
	n, e := f.resolve(name, true)
	if e != nil {
		return nil, perr("open", name, e)
	}
	i := info{path.Base(name), n}
	if n.mode.IsDir() {
		entries, e := f.ReadDir(name)
		if e != nil {
			return nil, perr("open", name, e)
		}
		return &dirFile{info: i, entries: entries}, nil
	}
	if !n.mode.IsRegular() {
		return nil, perr("open", name, fs.ErrInvalid)
	}
	if n.size > 1<<31-1 {
		return nil, perr("open", name, errors.New("squashfs: file too large to read into memory"))
	}
	b, e := f.data(n)
	if e != nil {
		return nil, perr("open", name, e)
	}
	return &regularFile{info: i, Reader: bytes.NewReader(b)}, nil
}

type regularFile struct {
	info info
	*bytes.Reader
}

func (f *regularFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *regularFile) Close() error               { return nil }

type dirFile struct {
	info    info
	entries []fs.DirEntry
	pos     int
}

func (d *dirFile) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *dirFile) Close() error               { return nil }
func (d *dirFile) Read([]byte) (int, error)   { return 0, fs.ErrInvalid }
func (d *dirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if n > 0 && d.pos == len(d.entries) {
		return nil, io.EOF
	}
	end := len(d.entries)
	if n > 0 && n < end-d.pos {
		end = d.pos + n
	}
	v := d.entries[d.pos:end]
	d.pos = end
	return v, nil
}
