package booking

import (
	"slices"
	"time"
)

type Status string

const (
	StatusPending    Status = "pending"     // requested by customer, waiting for provider
	StatusAccepted   Status = "accepted"    // provider accepted, waiting for payment
	StatusRejected   Status = "rejected"    // provider declined (terminal)
	StatusConfirmed  Status = "confirmed"   // paid (slot locked in)
	StatusInProgress Status = "in_progress" // provider started the job
	StatusCompleted  Status = "completed"   // job done
	StatusCancelled  Status = "cancelled"   // cancelled by someone (terminal)
	StatusDisputed   Status = "disputed"    // customer raised a dispute; admin decides
	StatusExpired    Status = "expired"     // nobody acted in time (terminal)
)

// Actor identifies who requests a transition.
type Actor string

const (
	ActorCustomer Actor = "customer"
	ActorProvider Actor = "provider"
	ActorAdmin    Actor = "admin"
	ActorSystem   Actor = "system"
)

// transitions is the single source of truth for the booking lifecycle:
// from-status -> to-status -> actors allowed to make that move.
//
//	pending ──accept──► accepted ──payment──► confirmed ──start──► in_progress ──complete──► completed
//	   │ reject/cancel/expire  │ cancel/expire        │ cancel                 │ dispute            │ dispute
//	   ▼                       ▼                      ▼                        ▼                    ▼
//	rejected/cancelled/expired cancelled/expired   cancelled               disputed ──admin──► completed | cancelled
var transitions = map[Status]map[Status][]Actor{
	StatusPending: {
		StatusAccepted:  {ActorProvider},
		StatusRejected:  {ActorProvider},
		StatusCancelled: {ActorCustomer, ActorAdmin},
		StatusExpired:   {ActorSystem},
	},
	StatusAccepted: {
		StatusConfirmed: {ActorSystem}, // only a verified payment confirms a booking
		StatusCancelled: {ActorCustomer, ActorProvider, ActorAdmin},
		StatusExpired:   {ActorSystem},
	},
	StatusConfirmed: {
		StatusInProgress: {ActorProvider},
		StatusCancelled:  {ActorCustomer, ActorProvider, ActorAdmin},
	},
	StatusInProgress: {
		StatusCompleted: {ActorProvider, ActorAdmin},
		StatusDisputed:  {ActorCustomer},
	},
	StatusCompleted: {
		StatusDisputed: {ActorCustomer},
	},
	StatusDisputed: {
		StatusCompleted: {ActorAdmin},
		StatusCancelled: {ActorAdmin},
	},
}

// CanTransition reports whether actor may move a booking from -> to.
func CanTransition(from, to Status, actor Actor) bool {
	return slices.Contains(transitions[from][to], actor)
}

// AllowedNext lists the statuses an actor can move to from the current one (used by the UI).
func AllowedNext(from Status, actor Actor) []Status {
	var out []Status
	for to, actors := range transitions[from] {
		if slices.Contains(actors, actor) {
			out = append(out, to)
		}
	}
	slices.Sort(out)
	return out
}

// HoldsSlot reports whether a status blocks the provider's calendar
// (must match the WHERE clause of the bookings_no_overlap constraint).
func HoldsSlot(s Status) bool {
	return s == StatusPending || s == StatusAccepted || s == StatusConfirmed || s == StatusInProgress
}

// DisputeWindow is how long after completion a customer may open a dispute.
const DisputeWindow = 7 * 24 * time.Hour

// RefundDecision is the outcome of the cancellation policy.
type RefundDecision struct {
	Percent int    `json:"percent"`
	Policy  string `json:"policy"`
}

// CancellationRefund applies the published cancellation policy:
//   - nothing was paid (pending/accepted)      → 0% (no payment to refund)
//   - provider or admin cancels                → 100%
//   - customer cancels ≥ 24h before the start  → 100%
//   - customer cancels < 24h before the start  → 50%
func CancellationRefund(status Status, actor Actor, startsAt, now time.Time) RefundDecision {
	if status != StatusConfirmed {
		return RefundDecision{Percent: 0, Policy: "no_payment_captured"}
	}
	switch actor {
	case ActorProvider:
		return RefundDecision{Percent: 100, Policy: "provider_cancelled"}
	case ActorAdmin:
		return RefundDecision{Percent: 100, Policy: "admin_cancelled"}
	}
	if startsAt.Sub(now) >= 24*time.Hour {
		return RefundDecision{Percent: 100, Policy: "customer_cancelled_24h_plus"}
	}
	return RefundDecision{Percent: 50, Policy: "customer_cancelled_late"}
}

// RefundAmount converts a percentage to minor units without floating point.
func RefundAmount(paidCents int64, percent int) int64 {
	return paidCents * int64(percent) / 100
}
