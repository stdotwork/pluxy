package zstd

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
)

func decompress(frame []byte) ([]byte, error) {
	r, err := NewReader(frame)
	if err != nil {
		return nil, err
	}
	content, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	sizeAt := 6
	if frame[4]&singleSegment != 0 {
		sizeAt = 5
	}
	if uint64(len(content)) != binary.LittleEndian.Uint64(frame[sizeAt:]) {
		return nil, errors.New("the content has another size than the frame says")
	}
	return content, nil
}

func check(t testing.TB, src []byte) []byte {
	t.Helper()
	frame := Compress(src)
	got, err := decompress(frame)
	if err != nil {
		t.Fatalf("%d bytes do not decode: %v", len(src), err)
	}
	if !bytes.Equal(got, src) {
		t.Fatalf("%d bytes decode to %d other bytes", len(src), len(got))
	}
	if most := len(src) + 3*(len(src)/maxBlock+1) + 14; len(frame) > most {
		t.Fatalf("%d bytes became %d, want at most %d", len(src), len(frame), most)
	}
	return frame
}

func random(n, symbols int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, 1))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.IntN(symbols))
	}
	return b
}

func skewed(n int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, 2))
	b := make([]byte, n)
	for i := range b {
		for rng.IntN(2) == 0 && b[i] < 255 {
			b[i]++
		}
	}
	return b
}

func mixed(n int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, 3))
	var b []byte
	for len(b) < n {
		size := 1 + rng.IntN(1<<rng.IntN(18))
		switch {
		case len(b) == 0 || rng.IntN(3) == 0:
			b = append(b, random(size, 1+rng.IntN(256), rng.Uint64())...)
		case rng.IntN(8) == 0:
			b = append(b, bytes.Repeat([]byte{byte(rng.Uint32())}, size)...)
		default:
			for from := rng.IntN(len(b)); size > 0; size-- {
				b = append(b, b[from])
				from++
			}
		}
	}
	return b[:n]
}

func TestRoundTripSizes(t *testing.T) {
	sizes := []int{}
	for n := range 300 {
		sizes = append(sizes, n)
	}
	for _, border := range []int{1023, 1 << 10, 4096, 1 << 14, 1 << 16, maxBlock, 2 * maxBlock, 1 << 20} {
		sizes = append(sizes, border-1, border, border+1, border+9)
	}
	for _, n := range sizes {
		check(t, random(n, 256, uint64(n)))
		check(t, random(n, 60, uint64(n)))
		check(t, skewed(n, uint64(n)))
		check(t, mixed(n, uint64(n)))
		check(t, make([]byte, n))
		check(t, bytes.Repeat([]byte("a line of text\n"), n/15+1)[:n])
	}
}

func TestRoundTripMixtures(t *testing.T) {
	for seed := range uint64(100) {
		rng := rand.New(rand.NewPCG(seed, 4))
		check(t, mixed(1+rng.IntN(300<<10), seed))
	}
}

func TestEveryAlphabetSize(t *testing.T) {
	for symbols := 1; symbols <= 256; symbols++ {
		check(t, random(3000, symbols, uint64(symbols)))
		text := random(3000, symbols, uint64(symbols))
		for i := range text {
			text[i] = 255 - text[i]
		}
		check(t, text)
	}
}

func TestCodeLengthsAreLimited(t *testing.T) {
	var b []byte
	for s, count, next := 0, 1, 1; len(b) < 60000; s++ {
		b = append(b, bytes.Repeat([]byte{byte(s)}, count)...)
		count, next = next, count+next
	}
	rand.New(rand.NewPCG(5, 5)).Shuffle(len(b), func(i, j int) { b[i], b[j] = b[j], b[i] })
	if frame := check(t, b); len(frame) > len(b)/2 {
		t.Fatalf("%d bytes became %d", len(b), len(frame))
	}
}

func TestManyShortSequences(t *testing.T) {
	words := make([][]byte, 256)
	for i := range words {
		words[i] = random(4, 256, uint64(i))
	}
	rng := rand.New(rand.NewPCG(6, 6))
	var b []byte
	for len(b) < 3*maxBlock {
		b = append(b, words[rng.IntN(len(words))]...)
	}
	check(t, b)
}

func TestMostSequencesInOneBlock(t *testing.T) {
	const count, match = 32600, 4
	src := bytes.Repeat([]byte("a"), 1+count*match)
	e := new(encoder)
	e.reset()
	e.emit(src[:1], 1, match)
	for range count - 1 {
		e.emit(nil, 1, match)
	}
	e.writeLiterals(&e.block)
	e.writeSequences(&e.block)
	frame := binary.LittleEndian.AppendUint32(nil, magic)
	frame = append(frame, contentSize64|singleSegment)
	frame = binary.LittleEndian.AppendUint64(frame, uint64(len(src)))
	header := len(e.block.out)<<3 | blockCompress<<1 | 1
	frame = append(frame, byte(header), byte(header>>8), byte(header>>16))
	got, err := decompress(append(frame, e.block.out...))
	if err != nil || !bytes.Equal(got, src) {
		t.Fatalf("a block of %d sequences decodes to %d bytes: %v", count, len(got), err)
	}
}

func TestRepeatsAcrossTheConversationAreFound(t *testing.T) {
	part := random(200<<10, 256, 7)
	b := append(bytes.Clone(part), random(600<<10, 256, 8)...)
	b = append(b, part...)
	if saved := len(b) - len(check(t, b)); saved < 199<<10 {
		t.Fatalf("a 200 KiB repeat 800 KiB back saved %d bytes", saved)
	}
}

func TestLargerThanTheWindow(t *testing.T) {
	part := random(1<<20, 256, 9)
	b := append(bytes.Clone(part), random(maxWindow-len(part)-5, 256, 10)...)
	b = append(b, part...)
	frame := check(t, b)
	if frame[4]&singleSegment != 0 || frame[5] != 0x68 || binary.LittleEndian.Uint64(frame[6:]) != uint64(len(b)) {
		t.Fatalf("frame header % x, want an 8 MiB window and the content size", frame[:14])
	}
	check(t, append(random(maxWindow, 256, 11), part...))
}

func TestConcurrentCallsKeepTheirOwnBytes(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			src := []byte(strings.Repeat(fmt.Sprintf("words of %d ", i), 20000))
			for range 5 {
				if got, err := decompress(Compress(src)); err != nil || !bytes.Equal(got, src) {
					t.Errorf("call %d decodes to other bytes: %v", i, err)
				}
			}
		})
	}
	wg.Wait()
}

func FuzzCompress(f *testing.F) {
	f.Add([]byte("abcabcabcabcabc"), uint16(1))
	f.Add(mixed(5000, 1), uint16(40))
	f.Add(random(300, 256, 2), uint16(900))
	f.Fuzz(func(t *testing.T, part []byte, times uint16) {
		if len(part) == 0 {
			check(t, part)
			return
		}
		b := bytes.Repeat(part, min(int(times)+1, (300<<10)/len(part)+1))
		for i := len(part); i < len(b); i += 97 + int(part[i%len(part)]) {
			b[i] ^= byte(i)
		}
		check(t, b)
	})
}

func conversation(n int) []byte {
	rng := rand.New(rand.NewPCG(13, 13))
	words := make([]string, 3000)
	for i := range words {
		word := make([]byte, 2+rng.IntN(9))
		for j := range word {
			word[j] = "etaoinshrdlucmfw"[min(rng.IntN(16), rng.IntN(16))]
		}
		words[i] = string(word)
	}
	var lines []string
	b := []byte(`{"input":[`)
	for len(b) < n {
		b = append(b, `{"type":"function_call_output","output":"`...)
		for range 40 {
			if len(lines) > 100 && rng.IntN(5) == 0 {
				b = append(b, lines[rng.IntN(len(lines))]...)
				continue
			}
			line := `\n\t`
			for range 4 + rng.IntN(8) {
				line += words[int(float64(len(words))*rng.Float64()*rng.Float64()*rng.Float64())] + " "
			}
			lines = append(lines, line)
			b = append(b, line...)
		}
		b = append(b, `"},`...)
	}
	return b[:n]
}

func TestConversationIsSmallerThanWithGzip(t *testing.T) {
	src := conversation(300 << 10)
	var gz bytes.Buffer
	w, err := gzip.NewWriterLevel(&gz, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(src); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if n := len(check(t, src)); n >= gz.Len() {
		t.Fatalf("%d bytes became %d, and %d with gzip level 4", len(src), n, gz.Len())
	}
}

func TestDamagedFramesAreCaught(t *testing.T) {
	src := mixed(100<<10, 12)
	frame := Compress(src)
	caught := 0
	for i := range 200 {
		damaged := bytes.Clone(frame)
		damaged[13+i*(len(frame)-13)/200] ^= 1 << (i % 8)
		if got, err := decompress(damaged); err != nil || !bytes.Equal(got, src) {
			caught++
		}
	}
	if caught < 190 {
		t.Fatalf("only %d of 200 damaged frames were caught; a few flipped bits may be padding, no more", caught)
	}
}
