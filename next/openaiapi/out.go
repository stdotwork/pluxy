package openaiapi

import (
	"io"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

type Sender interface {
	StartBody(format, contentType string) error
	StartReply(format string, reply llm.EndpointReply) error
	Body(chunk string) error
	Finish(f llm.Finish, usage *llm.Usage) error
}

type BodyOut interface {
	Sender
	BodyWriter() io.WriteCloser
}

type StreamOut struct{ *sdk.Stream }

func (s StreamOut) BodyWriter() io.WriteCloser { return s.Stream.BodyWriter() }
