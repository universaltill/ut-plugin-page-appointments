package calendar

import (
	"errors"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/checkout"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

// Eraser is implemented by a Store that can blank a client's first name on a
// booking and its whole chain at once (a client's erasure request,
// appointment-v1 section 1). A Store without it gets no erase button.
type Eraser interface {
	Erase(appointmentID, actorUserID string) (int, error)
}

// Receipt is a paid till receipt the operator can pick to complete a visit.
type Receipt struct {
	ID       string // sale id
	No       string // printed receipt number
	At       time.Time
	Total    money.Money
	IsRefund bool
}

// ReceiptDesk is implemented by a Store that can list recent receipts and
// complete a visit with one (the manual path of checkout.Processor, B2). A
// Store without it gets no "complete with a receipt" button.
type ReceiptDesk interface {
	// Receipts lists recent paid sales, newest first.
	Receipts() ([]Receipt, error)
	CompleteByReceipt(appointmentID, saleID, actorUserID string) (checkout.Outcome, error)
}

func init() {
	userErrors = append(userErrors, checkout.ErrReceiptNotPaid, checkout.ErrUnknownAppointment, ErrReceiptsDenied)
}

// ErrReceiptsDenied is the receipt lookup refused by the host because the
// plugin's own view:sales consent or views_used is missing, for every role
// (core does not role-gate a page plugin's view_query). The picker says so
// instead of showing a host error page (#7267).
var ErrReceiptsDenied = errors.New("receipts_denied")

func (e *env) canErase(b Booking) bool {
	_, ok := e.deps.Store.(Eraser)
	return ok && (b.FirstName != "" || b.CustomerRef != "") && e.op.IsManager()
}

// eraseCheck is the confirmation screen of an erasure.
func (e *env) eraseCheck(b Booking) *Document {
	tk := token(b.ID)
	return &Document{Version: 1, Title: Key("appt.cal.confirm"), Components: []Component{
		heading(e.t.lit("appt.cal.erase_q", e.clientName(b), e.span(b))),
		notice("warn", Key("appt.cal.erase_body")),
		button("erase_"+tk, Key("appt.cal.v.erase"), "danger"),
		button("open_"+tk, Key("appt.cal.back"), "secondary"),
	}}
}

// erase blanks the name on the booking's whole chain.
func (e *env) erase(b Booking) (*Document, error) {
	if !e.op.IsManager() {
		return e.detail(b, e.errNotice(errManagerRequired)), nil
	}
	er, ok := e.deps.Store.(Eraser)
	if !ok {
		return e.detail(b, e.errNotice(engine.ErrInvalid)), nil
	}
	if _, err := er.Erase(b.ID, e.op.ActorID()); err != nil {
		if errors.Is(err, ErrGone) {
			return e.dayCal(e.date(b.Start), e.errNotice(errGone))
		}
		return nil, err
	}
	fresh, ok, err := e.deps.Store.Booking(b.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return e.dayCal(e.date(b.Start), notice("info", Key("appt.cal.erased")))
	}
	return e.detail(fresh, notice("info", Key("appt.cal.erased"))), nil
}
