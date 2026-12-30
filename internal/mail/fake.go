package mail

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// FakeSent is one message recorded by FakeMail.Send.
type FakeSent struct {
	Outbound
	MessageID string
	SentAt    time.Time
}

// FakeMail is an in-memory Transport and Source for tests and golden
// scenarios. It never touches the network.
type FakeMail struct {
	mu     sync.Mutex
	sent   []FakeSent
	queue  []Inbound
	nextID int
}

var (
	_ Transport = (*FakeMail)(nil)
	_ Source    = (*FakeMail)(nil)
)

// NewFakeMail returns an empty FakeMail.
func NewFakeMail() *FakeMail { return &FakeMail{} }

func (f *FakeMail) Name() string { return "fake" }

// Send records the outbound message and assigns it a Message-ID.
func (f *FakeMail) Send(ctx context.Context, m Outbound) (Sent, error) {
	if err := ctx.Err(); err != nil {
		return Sent{}, err
	}
	if m.To == "" {
		return Sent{}, fmt.Errorf("fake: empty To address")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	id := fmt.Sprintf("<fake-%d-%d@aran.local>", f.nextID, time.Now().UnixNano())
	f.sent = append(f.sent, FakeSent{
		Outbound:  m,
		MessageID: id,
		SentAt:    time.Now().UTC(),
	})
	return Sent{MessageID: id}, nil
}

// Sent returns a copy of every recorded outbound message, in send order.
func (f *FakeMail) Sent() []FakeSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]FakeSent, len(f.sent))
	copy(out, f.sent)
	return out
}

// Inject queues an inbound message for the next Fetch. An empty ReceivedAt is
// stamped with the current time; an empty MessageID is generated.
func (f *FakeMail) Inject(in Inbound) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.ReceivedAt.IsZero() {
		in.ReceivedAt = time.Now().UTC()
	}
	if in.MessageID == "" {
		f.nextID++
		in.MessageID = fmt.Sprintf("<fake-in-%d@aran.local>", f.nextID)
	}
	if in.References != nil {
		refs := make([]string, len(in.References))
		copy(refs, in.References)
		in.References = refs
	}
	f.queue = append(f.queue, in)
}

// Fetch returns and clears queued inbound messages received at or after since
// (a zero since returns everything).
func (f *FakeMail) Fetch(ctx context.Context, since time.Time) ([]Inbound, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Inbound
	for _, in := range f.queue {
		if !since.IsZero() && !in.ReceivedAt.IsZero() && in.ReceivedAt.Before(since) {
			continue
		}
		out = append(out, in)
	}
	f.queue = nil
	return out, nil
}

// Reset clears the recorded outbox and the inbound queue.
func (f *FakeMail) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = nil
	f.queue = nil
}
