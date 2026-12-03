package route

import (
	"encoding/binary"
	"encoding/hex"
	"hash/maphash"

	"github.com/stdotwork/pluxy/next/llm"
)

var printSeed = maphash.MakeSeed()

const (
	sysPrefixBytes       = 256
	maxContinuationPairs = 32
)

type conversation struct {
	sys        uint64
	opening    uint64
	hasOpening bool
	key        string
	tail       uint64
	hasTail    bool
	items      []llm.Item
	seq        []int
}

func writeUint64(h *maphash.Hash, v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	_, _ = h.Write(b[:])
}

func writeString(h *maphash.Hash, s string) {
	writeUint64(h, uint64(len(s)))
	_, _ = h.WriteString(s)
}

func writeBytes(h *maphash.Hash, b []byte) {
	writeUint64(h, uint64(len(b)))
	_, _ = h.Write(b)
}

func writeBool(h *maphash.Hash, v bool) {
	if v {
		_ = h.WriteByte(1)
	} else {
		_ = h.WriteByte(0)
	}
}

func itemPrint(it llm.Item) uint64 {
	var h maphash.Hash
	h.SetSeed(printSeed)
	writeString(&h, it.Type)
	writeString(&h, it.Role)
	writeString(&h, it.Name)
	writeString(&h, it.Arguments)
	writeBool(&h, it.Custom)
	writeString(&h, it.Output)
	writeBool(&h, it.IsError)
	writeString(&h, it.Text)
	writeUint64(&h, uint64(len(it.Content)))
	for _, p := range it.Content {
		writeString(&h, p.Type)
		writeString(&h, p.Text)
		writeString(&h, p.URL)
		writeString(&h, p.FileID)
		writeString(&h, p.FileData)
		writeString(&h, p.Filename)
		writeString(&h, p.Format)
		writeBytes(&h, p.Data)
	}
	return h.Sum64()
}

func pairHash(a, b uint64) uint64 {
	var h maphash.Hash
	h.SetSeed(printSeed)
	writeUint64(&h, a)
	writeUint64(&h, b)
	return h.Sum64()
}

func isSystemMessage(it llm.Item) bool {
	return it.Type == llm.ItemTypeMessage && (it.Role == llm.RoleSystem || it.Role == llm.RoleDeveloper)
}

func conversationOf(req llm.Request) conversation {
	var sh maphash.Hash
	sh.SetSeed(printSeed)
	rem := sysPrefixBytes
	writePrefix := func(s string) {
		if rem <= 0 || len(s) == 0 {
			return
		}
		if len(s) > rem {
			s = s[:rem]
		}
		_, _ = sh.WriteString(s)
		rem -= len(s)
	}

	firstUser := -1
	reply := -1
	var seq []int
	if len(req.Items) > 0 {
		seq = make([]int, 0, len(req.Items))
	}
	for i := range req.Items {
		it := &req.Items[i]
		if isSystemMessage(*it) {
			for j := range it.Content {
				if it.Content[j].Type == llm.PartText {
					writePrefix(it.Content[j].Text)
				}
			}
			writePrefix(it.Text)
			continue
		}
		if it.Type == llm.ItemTypeReasoning || it.Type == llm.ItemTypeNative {
			continue
		}
		isUser := it.Type == llm.ItemTypeMessage && it.Role == llm.RoleUser
		if firstUser < 0 && isUser {
			firstUser = len(seq)
		} else if firstUser >= 0 && reply < 0 && !isUser {
			reply = len(seq)
		}
		seq = append(seq, i)
	}

	c := conversation{
		sys:   sh.Sum64(),
		items: req.Items,
		seq:   seq,
	}
	if firstUser >= 0 {
		end := len(seq)
		if reply >= 0 {
			end = reply
		}
		var oh maphash.Hash
		oh.SetSeed(printSeed)
		writeUint64(&oh, c.sys)
		for _, idx := range seq[firstUser:end] {
			writeUint64(&oh, itemPrint(req.Items[idx]))
		}
		c.opening = oh.Sum64()
		c.hasOpening = true
		if reply >= 0 {
			writeUint64(&oh, itemPrint(req.Items[seq[reply]]))
			var raw [8]byte
			binary.BigEndian.PutUint64(raw[:], oh.Sum64())
			var buf [len("derived:") + 16]byte
			copy(buf[:], "derived:")
			hex.Encode(buf[len("derived:"):], raw[:])
			c.key = string(buf[:])
		}
	}
	if n := len(seq); n >= 2 {
		c.tail = pairHash(itemPrint(req.Items[seq[n-2]]), itemPrint(req.Items[seq[n-1]]))
		c.hasTail = true
	}
	return c
}

func pairs(c conversation, maxPairs int) []uint64 {
	n := len(c.seq)
	if n < 2 || maxPairs <= 0 {
		return nil
	}
	count := min(n-1, maxPairs)
	out := make([]uint64, count)
	right := itemPrint(c.items[c.seq[n-1]])
	for i := range count {
		left := itemPrint(c.items[c.seq[n-2-i]])
		out[i] = pairHash(left, right)
		right = left
	}
	return out
}
