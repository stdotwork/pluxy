package geminigenerate

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
)

var serverPartsTag = []byte("pluxy:gemini-server-part:1\n")

func serverPart(pm map[string]json.RawMessage) bool {
	return !isNull(pm["toolCall"]) || !isNull(pm["toolResponse"])
}

func packServerPart(part json.RawMessage) string {
	payload := append(append([]byte(nil), serverPartsTag...), part...)
	packed := binary.AppendUvarint([]byte{0x0a}, uint64(len(payload)))
	return base64.StdEncoding.EncodeToString(append(packed, payload...))
}

func unpackServerPart(opaque string) (json.RawMessage, bool) {
	if !IsThoughtSignature(opaque) {
		return nil, false
	}
	b, err := base64.StdEncoding.DecodeString(opaque)
	if err != nil || len(b) == 0 || b[0] != 0x0a {
		return nil, false
	}
	n, size := binary.Uvarint(b[1:])
	if size <= 0 || uint64(len(b)-1-size) != n {
		return nil, false
	}
	payload, ok := bytes.CutPrefix(b[1+size:], serverPartsTag)
	if !ok || !json.Valid(payload) {
		return nil, false
	}
	return payload, true
}
