package nostart

import (
	"context"

	"github.com/stdotwork/pluxy/next/llm"
)

const Code = "not_started"

type key struct{}

func With(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, true)
}

func In(ctx context.Context) bool {
	return ctx.Value(key{}) != nil
}

func Refusal(message string) *llm.Error {
	return &llm.Error{Code: Code, Message: message}
}

func Refused(e *llm.Error) bool {
	return e != nil && e.Code == Code
}
