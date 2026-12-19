package main

import "encoding/json"

func fixSchema(schema json.RawMessage) (json.RawMessage, bool) {
	out, changed, _ := fixSchemaForMode(schema, false)
	return out, changed
}
