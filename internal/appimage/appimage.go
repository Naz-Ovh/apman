package appimage

import (
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"apman.naz.ovh/internal/squashfs"
)

type Type int

const (
	TypeUnknown Type = 0
	Type1       Type = 1
	Type2       Type = 2
)

var (
	ErrNotAppImage        = errors.New("appimage: not an AppImage")
	ErrUnsupportedPayload = errors.New("appimage: unsupported payload")
)

type Info struct {
	Path        string
	Type        Type
	Arch        string
	Offset      int64
	PayloadKind string
	UpdateInfo  string
	DesktopName string
	DesktopFile []byte
	Icon        []byte
	IconExt     string
	Name        string
	Version     string
}

func Inspect(path string) (*Info, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(absolute)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	ef, err := elf.NewFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotAppImage, err)
	}
	defer ef.Close()
	info := &Info{Path: absolute, Name: fileName(absolute)}
	header := make([]byte, 64)
	n, _ := file.ReadAt(header, 0)
	if n >= 11 && string(header[8:10]) == "AI" {
		switch header[10] {
		case 1:
			info.Type = Type1
		case 2:
			info.Type = Type2
		}
	}
	switch ef.Machine {
	case elf.EM_X86_64:
		info.Arch = "x86_64"
	case elf.EM_AARCH64:
		info.Arch = "aarch64"
	case elf.EM_386:
		info.Arch = "i686"
	case elf.EM_ARM:
		info.Arch = "armhf"
	case elf.EM_RISCV:
		info.Arch = "riscv64"
	default:
		info.Arch = strings.ToLower(ef.Machine.String())
	}
	if section := ef.Section(".upd_info"); section != nil {
		data, e := section.Data()
		if e != nil {
			return nil, e
		}
		info.UpdateInfo = strings.Trim(string(data), "\x00 ")
	}
	if info.Type == Type1 {
		info.PayloadKind = "iso9660"
		return info, fmt.Errorf("%w: iso9660", ErrUnsupportedPayload)
	}
	var shoff uint64
	var shentsize, shnum uint16
	if ef.Class == elf.ELFCLASS64 && n >= 64 {
		shoff = ef.ByteOrder.Uint64(header[40:48])
		shentsize = ef.ByteOrder.Uint16(header[58:60])
		shnum = ef.ByteOrder.Uint16(header[60:62])
	} else if ef.Class == elf.ELFCLASS32 && n >= 52 {
		shoff = uint64(ef.ByteOrder.Uint32(header[32:36]))
		shentsize = ef.ByteOrder.Uint16(header[46:48])
		shnum = ef.ByteOrder.Uint16(header[48:50])
	} else {
		return nil, fmt.Errorf("%w: invalid ELF header", ErrNotAppImage)
	}
	sectionCount := uint64(shnum)
	if sectionCount == 0 && shoff != 0 {
		sectionCount = uint64(len(ef.Sections))
	}
	end := shoff + uint64(shentsize)*sectionCount
	for _, p := range ef.Progs {
		if p.Off+p.Filesz > end {
			end = p.Off + p.Filesz
		}
	}
	info.Offset = int64(end)
	magic := make([]byte, 6)
	got, _ := file.ReadAt(magic, info.Offset)
	switch {
	case got >= 4 && string(magic[:4]) == "hsqs":
		info.PayloadKind = "squashfs"
		if info.Type == TypeUnknown {
			info.Type = Type2
		}
	case got >= 6 && string(magic) == "DWARFS":
		info.PayloadKind = "dwarfs"
		return info, fmt.Errorf("%w: dwarfs", ErrUnsupportedPayload)
	default:
		info.PayloadKind = "unknown"
		if info.Type == TypeUnknown {
			return nil, fmt.Errorf("%w: unknown payload", ErrNotAppImage)
		}
		return info, fmt.Errorf("%w: unknown payload", ErrUnsupportedPayload)
	}
	fsys, err := squashfs.Open(file, info.Offset)
	if err != nil {
		if errors.Is(err, squashfs.ErrUnsupportedCompression) {
			return info, fmt.Errorf("%w: %w", ErrUnsupportedPayload, err)
		}
		return info, err
	}
	if err = readPayload(info, fsys); err != nil {
		return info, err
	}
	return info, nil
}
func fileName(p string) string {
	base := filepath.Base(p)
	ext := filepath.Ext(base)
	if strings.EqualFold(ext, ".appimage") {
		return strings.TrimSuffix(base, ext)
	}
	return base
}
