package route

import (
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/upheader"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const ProviderPaidTimeout = "paid_timeout"

const credentialNone = "none"

const paidTimeoutWhy = "the provider did not answer in time, and may still have run this request and charged for it. " +
	"pluxy did not send it to another paid account, so that it is not charged twice, and no subscription or server without a key could answer it. " +
	"You can send it again, which may be charged a second time, or first check the provider's usage page to see if this one was charged. The cause: "

func PaidTwiceIfRetried(e *llm.Error) bool {
	return e != nil && (e.ProviderCode == llm.ProviderConnectionLost || e.ProviderCode == ProviderPaidTimeout)
}

func (c *call) costs(t target) bool {
	if c.req.ReadOnly || c.req.Free || c.req.Count {
		return false
	}
	return !c.unpaid(t) && !c.r.state.coveredByPlan(t.a, t.model, c.r.now())
}

func (c *call) unpaid(t target) bool { return t.a.keyless() && !c.priced(t) }

func unpaidLoss(e *llm.Error) *llm.Error {
	x := *e
	x.ProviderCode = ""
	x.Message = "the connection to the server was lost before it answered: " + strings.TrimPrefix(e.Message, llm.ConnectionLostWhy)
	return &x
}

func (a *Account) keyless() bool {
	return a.kind() == credentialNone && len(upheader.Secrets(a.Headers)) == 0 && !upheader.Copies(a.Headers)
}

func (c *call) priced(t target) bool {
	return slices.ContainsFunc([]string{t.model, t.upstream, c.steps[t.step].Model}, func(name string) bool {
		p, ok := usage.EnteredPrice(c.r.prices, name)
		return ok && p.Charges()
	})
}

func (s *search) leftToThePerson(ev llm.Event) llm.Event {
	if s.paidTimeout == nil || ev.Error == nil || ev.Error.Code == llm.CodeCancelled {
		return ev
	}
	e := *s.paidTimeout
	e.ProviderCode, e.Retryable, e.Message = ProviderPaidTimeout, false, paidTimeoutWhy+e.Message
	return errorEvent(&e)
}
