package route

import (
	"github.com/stdotwork/pluxy/sdk/llm"
)

const ProviderPaidTimeout = "paid_timeout"

const paidTimeoutWhy = "the provider did not answer in time, but it may still have run this request and charged for it. " +
	"pluxy does not pay for a request twice, so no other paid account got it, and no account covered by a plan could answer it. " +
	"Sending it again may be charged again: "

func PaidTwiceIfRetried(e *llm.Error) bool {
	return e != nil && (e.ProviderCode == llm.ProviderConnectionLost || e.ProviderCode == ProviderPaidTimeout)
}

func (c *call) costs(t target) bool {
	return !c.req.ReadOnly && !c.req.Free && !c.req.Count && !c.r.state.coveredByPlan(t.a, t.model, c.r.now())
}

func (s *search) leftToThePerson(ev llm.Event) llm.Event {
	if s.paidTimeout == nil || ev.Error == nil || ev.Error.Code == llm.CodeCancelled {
		return ev
	}
	e := *s.paidTimeout
	e.ProviderCode, e.Retryable, e.Message = ProviderPaidTimeout, false, paidTimeoutWhy+e.Message
	return errorEvent(&e)
}
