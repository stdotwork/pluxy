package usage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

func recordsOneByOne(f io.Reader, keep func([]byte) bool) (out []Event) {
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if keep == nil || keep(line) {
			if e, ok := decodeRecord(line); ok {
				out = append(out, e)
			}
		}
		if err != nil {
			return out
		}
	}
}

func TestADayFileReadsInOrderAsLineByLine(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	odd := []string{"", "  ", "{", `{"v":2,"seq":9}`, "null", `{"v":1}`, `{"v":1,"seq":"x"}`, strings.Repeat("x", 70<<10)}
	keep := func(line []byte) bool { return !bytes.Contains(line, []byte(`"left"`)) }
	for _, lines := range []int{0, 1, 127, 128, 129, 1000, recordBatch - 1, recordBatch, recordBatch + 1, 2*recordBatch + 300} {
		var file bytes.Buffer
		for i := range lines {
			switch rng.IntN(20) {
			case 0:
				file.WriteString(odd[rng.IntN(len(odd))])
			default:
				b, err := json.Marshal(diskEvent{V: recordVersion, Event: Event{Seq: uint64(i), Model: []string{"m", "left"}[rng.IntN(2)]}})
				if err != nil {
					t.Fatal(err)
				}
				file.Write(b)
			}
			if i < lines-1 || rng.IntN(2) == 0 {
				file.WriteByte('\n')
			}
		}
		for _, k := range []func([]byte) bool{nil, keep} {
			var got []Event
			if err := readDayRecords(bytes.NewReader(file.Bytes()), k, func(e Event) { got = append(got, e) }); err != nil {
				t.Fatal(err)
			}
			if want := recordsOneByOne(bytes.NewReader(file.Bytes()), k); !reflect.DeepEqual(got, want) {
				t.Errorf("%d lines: %d records, want the same %d in the same order", lines, len(got), len(want))
			}
		}
	}
}
