package zstd

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

const (
	elfHeaderLen      = 64
	elfSectionLen     = 64
	elfCompressionLen = 24
)

// NewReader reads the content of a zstd frame. The standard library decodes zstd only in a
// compressed section of an ELF file, so the frame is read as one: https://go.dev/issue/62513
func NewReader(frame []byte) (io.Reader, error) {
	if len(frame) < 4 || binary.LittleEndian.Uint32(frame) != magic {
		return nil, errors.New("this is not a zstd frame")
	}
	file, err := elf.NewFile(bytes.NewReader(elfHolding(frame)))
	if err != nil {
		return nil, err
	}
	return file.Sections[1].Open(), nil
}

func elfHolding(frame []byte) []byte {
	names := []byte("\x00.debug\x00.names\x00")
	section := uint64(elfCompressionLen + len(frame))
	namesAt := elfHeaderLen + section
	var b bytes.Buffer
	b.Grow(int(namesAt) + len(names) + 3*elfSectionLen)
	for _, part := range []any{
		elf.Header64{
			Ident: [elf.EI_NIDENT]byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)},
			Type:  uint16(elf.ET_REL), Machine: uint16(elf.EM_X86_64), Version: uint32(elf.EV_CURRENT),
			Shoff: namesAt + uint64(len(names)), Ehsize: elfHeaderLen, Shentsize: elfSectionLen, Shnum: 3, Shstrndx: 2,
		},
		elf.Chdr64{Type: uint32(elf.COMPRESS_ZSTD), Size: math.MaxInt64, Addralign: 1},
		frame,
		names,
		elf.Section64{},
		elf.Section64{Name: 1, Type: uint32(elf.SHT_PROGBITS), Flags: uint64(elf.SHF_COMPRESSED), Off: elfHeaderLen, Size: section, Addralign: 1},
		elf.Section64{Name: 8, Type: uint32(elf.SHT_STRTAB), Off: namesAt, Size: uint64(len(names)), Addralign: 1},
	} {
		_ = binary.Write(&b, binary.LittleEndian, part)
	}
	return b.Bytes()
}
