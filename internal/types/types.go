package types

import "time"

type Role string

const (
	RoleOwner    Role = "owner"
	RoleApprover Role = "approver"
	RoleViewer   Role = "viewer"
)

type Autonomy string

const (
	AutonomyDraftOnly               Autonomy = "draft_only"
	AutonomyApproveSensitive        Autonomy = "approve_sensitive"
	AutonomyAutonomousWithinMandate Autonomy = "autonomous_within_mandate"
)

type CaseState string

const (
	StateOpen              CaseState = "open"
	StatePaidOnTime        CaseState = "paid_on_time"
	StatePaidLate          CaseState = "paid_late"
	StatePastDue           CaseState = "past_due"
	StateContactDiscovery  CaseState = "contact_discovery"
	StateInContact         CaseState = "in_contact"
	StateNegotiating       CaseState = "negotiating"
	StatePTPActive         CaseState = "ptp_active"
	StateSettlementPending CaseState = "settlement_pending"
	StateDisputed          CaseState = "disputed"
	StateEscalated         CaseState = "escalated"
	StateReferred          CaseState = "referred"
	StateSettled           CaseState = "settled"
	StateWrittenOff        CaseState = "written_off"
	StateVoid              CaseState = "void"
	StateOnHold            CaseState = "on_hold"
)

// Terminal reports whether no transition leaves this state.
func (s CaseState) Terminal() bool {
	switch s {
	case StatePaidOnTime, StatePaidLate, StateSettled, StateWrittenOff, StateVoid:
		return true
	}
	return false
}

type Event string

const (
	EvPaymentFull         Event = "payment_full"
	EvPartialPayment      Event = "partial_payment"
	EvDueDatePassed       Event = "due_date_passed"
	EvHumanReply          Event = "human_reply"
	EvPTPRecorded         Event = "ptp_recorded"
	EvPTPKept             Event = "ptp_kept"
	EvPTPBroken           Event = "ptp_broken"
	EvSettlementAgreed    Event = "settlement_agreed"
	EvSettlementMet       Event = "settlement_met"
	EvSettlementExpired   Event = "settlement_expired"
	EvDisputeOpened       Event = "dispute_opened"
	EvResolvedForCreditor Event = "resolved_for_creditor"
	EvConceded            Event = "conceded"
	EvLadderExhausted     Event = "ladder_exhausted"
	EvEscalate            Event = "escalate"
	EvHold                Event = "hold"
	EvResume              Event = "resume"
	EvContactFound        Event = "contact_found"
	EvContactNotFound     Event = "contact_not_found"
	EvNegotiating         Event = "negotiating"
	EvRefused             Event = "refused"
	EvContactSilent       Event = "contact_silent"
	EvReferred            Event = "referred"
	EvRecovered           Event = "recovered"
	EvAbandon             Event = "abandon"
	EvVoid                Event = "void"
)

type Org struct {
	ID        ID        `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type User struct {
	ID        ID        `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type Membership struct {
	OrgID     ID        `json:"org_id"`
	UserID    ID        `json:"user_id"`
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

type Invite struct {
	ID         ID         `json:"id"`
	OrgID      ID         `json:"org_id"`
	Email      string     `json:"email"`
	Role       Role       `json:"role"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AcceptedAt *time.Time `json:"accepted_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type APIToken struct {
	ID        ID        `json:"id"`
	OrgID     ID        `json:"org_id"`
	UserID    ID        `json:"user_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type DebtorKind string

const (
	DebtorBusiness DebtorKind = "business"
	DebtorConsumer DebtorKind = "consumer"
)

type Debtor struct {
	ID        ID         `json:"id"`
	Kind      DebtorKind `json:"kind"`
	Name      string     `json:"name"`
	LegalName string     `json:"legal_name"`
	RiskScore int        `json:"risk_score"`
	Notes     string     `json:"notes"`
	CreatedAt time.Time  `json:"created_at"`
}

type ContactKind string

const (
	ContactEmail   ContactKind = "email"
	ContactPhone   ContactKind = "phone"
	ContactAddress ContactKind = "address"
	ContactSocial  ContactKind = "social"
	ContactPostal  ContactKind = "postal"
)

type Verification string

const (
	VerifUnchecked Verification = "unchecked"
	VerifValid     Verification = "valid"
	VerifCatchAll  Verification = "catch_all"
	VerifRisky     Verification = "risky"
	VerifUnknown   Verification = "unknown"
	VerifInvalid   Verification = "invalid"
	VerifLive      Verification = "live"
)

type DebtorContact struct {
	ID           ID           `json:"id"`
	DebtorID     ID           `json:"debtor_id"`
	Kind         ContactKind  `json:"kind"`
	Value        string       `json:"value"`
	Role         string       `json:"role"`
	Source       string       `json:"source"`
	Verification Verification `json:"verification"`
	Confidence   float64      `json:"confidence"`
	VerifiedAt   *time.Time   `json:"verified_at,omitempty"`
	IsPrimary    bool         `json:"is_primary"`
	CreatedAt    time.Time    `json:"created_at"`
}

type Invoice struct {
	ID              ID        `json:"id"`
	Number          string    `json:"number"`
	DebtorID        ID        `json:"debtor_id"`
	AmountCents     int64     `json:"amount_cents"`
	Currency        string    `json:"currency"`
	IssueDate       Date      `json:"issue_date"`
	DueDate         Date      `json:"due_date"`
	TermsDays       int       `json:"terms_days"`
	Description     string    `json:"description"`
	Status          string    `json:"status"` // open | paid | void
	PaidCents       int64     `json:"paid_cents"`
	WrittenOffCents int64     `json:"written_off_cents"`
	Source          string    `json:"source"`
	ExternalRef     string    `json:"external_ref"`
	CreatedAt       time.Time `json:"created_at"`
}

// OutstandingCents is what is still owed.
func (i Invoice) OutstandingCents() int64 {
	out := i.AmountCents - i.PaidCents - i.WrittenOffCents
	if out < 0 {
		return 0
	}
	return out
}

type Case struct {
	ID              ID         `json:"id"`
	InvoiceID       ID         `json:"invoice_id"`
	DebtorID        ID         `json:"debtor_id"`
	State           CaseState  `json:"state"`
	Rung            int        `json:"rung"`
	Autonomy        Autonomy   `json:"autonomy"`
	NextActionAt    *time.Time `json:"next_action_at,omitempty"`
	NextActionKind  string     `json:"next_action_kind"`
	HoldReason      string     `json:"hold_reason"`
	PrevState       CaseState  `json:"prev_state"`
	EscalationLevel int        `json:"escalation_level"`
	OpenedAt        time.Time  `json:"opened_at"`
	ClosedAt        *time.Time `json:"closed_at,omitempty"`
	CloseReason     string     `json:"close_reason"`
}

type CaseTransition struct {
	ID          ID        `json:"id"`
	CaseID      ID        `json:"case_id"`
	From        CaseState `json:"from_state"`
	To          CaseState `json:"to_state"`
	Event       Event     `json:"event"`
	Actor       string    `json:"actor"` // system | agent | human:<user id>
	Reason      string    `json:"reason"`
	EvidenceIDs []ID      `json:"evidence_ids"`
	At          time.Time `json:"at"`
}

type CaseFilter struct {
	States []CaseState
	Limit  int
	Offset int
}

type Mandate struct {
	ID                 ID         `json:"id"`
	CaseID             ID         `json:"case_id"`
	Version            int        `json:"version"`
	FloorCents         int64      `json:"floor_cents"`
	Currency           string     `json:"currency"`
	MaxInstallments    int        `json:"max_installments"`
	MaxTermDays        int        `json:"max_term_days"`
	MaxDiscountBps     int        `json:"max_discount_bps"`
	AllowLateFeeWaiver bool       `json:"allow_late_fee_waiver"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
	CreatedBy          string     `json:"created_by"`
	CreatedAt          time.Time  `json:"created_at"`
}

type Job struct {
	ID             ID        `json:"id"`
	Kind           string    `json:"kind"`
	CaseID         ID        `json:"case_id"`
	RunAt          time.Time `json:"run_at"`
	State          string    `json:"state"`
	Attempts       int       `json:"attempts"`
	IdempotencyKey string    `json:"idempotency_key"`
	Payload        []byte    `json:"payload"`
	LastError      string    `json:"last_error"`
}
