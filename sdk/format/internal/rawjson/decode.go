package rawjson

import "github.com/stdotwork/pluxy/internal/jsonscan"

func Unmarshal(data []byte, v any) error { return jsonscan.Unmarshal(data, v) }

func UnmarshalValid(data []byte, v any) error { return jsonscan.UnmarshalValid(data, v) }

func Marshal(v any) ([]byte, error) { return jsonscan.Marshal(v) }
