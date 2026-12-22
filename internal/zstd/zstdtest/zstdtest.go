package zstdtest

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
)

const (
	headerLen        = 64
	sectionHeaderLen = 64
	compressionLen   = 24
	contentSizeAt    = 6
)

func Decompress(frame []byte) ([]byte, error) {
	at := contentSizeAt
	if len(frame) > 4 && frame[4]&(1<<5) != 0 {
		at--
	}
	if len(frame) < at+8 {
		return nil, errors.New("the frame is cut short")
	}
	size := binary.LittleEndian.Uint64(frame[at:])
	file, err := elf.NewFile(bytes.NewReader(wrap(frame, size)))
	if err != nil {
		return nil, err
	}
	content, err := file.Sections[1].Data()
	if err != nil {
		return nil, err
	}
	if uint64(len(content)) != size {
		return nil, errors.New("the content has another size than the frame says")
	}
	return content, nil
}

func wrap(frame []byte, size uint64) []byte {
	names := []byte("\x00.debug\x00.names\x00")
	var b bytes.Buffer
	put := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	sections := uint64(headerLen + compressionLen + len(frame) + len(names))
	put(elf.Header64{
		Ident: [elf.EI_NIDENT]byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)},
		Type:  uint16(elf.ET_REL), Machine: uint16(elf.EM_X86_64), Version: uint32(elf.EV_CURRENT),
		Shoff: sections, Ehsize: headerLen, Shentsize: sectionHeaderLen, Shnum: 3, Shstrndx: 2,
	})
	put(elf.Chdr64{Type: uint32(elf.COMPRESS_ZSTD), Size: size, Addralign: 1})
	b.Write(frame)
	b.Write(names)
	put(elf.Section64{})
	put(elf.Section64{Name: 1, Type: uint32(elf.SHT_PROGBITS), Flags: uint64(elf.SHF_COMPRESSED),
		Off: headerLen, Size: uint64(compressionLen + len(frame)), Addralign: 1})
	put(elf.Section64{Name: 8, Type: uint32(elf.SHT_STRTAB),
		Off: uint64(headerLen + compressionLen + len(frame)), Size: uint64(len(names)), Addralign: 1})
	return b.Bytes()
}
