package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Arman9444/ServiceSphere/internal/ai/agent"
	"github.com/Arman9444/ServiceSphere/internal/ai/llm"
	"github.com/Arman9444/ServiceSphere/internal/ai/nlp"
	"github.com/Arman9444/ServiceSphere/internal/ai/rag"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/catalog"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/provider"
	"github.com/Arman9444/ServiceSphere/internal/search"
)

type ragSource = rag.Source

// ---------- formatting ----------

func taka(cents int64) string {
	n := cents / 100
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return "৳" + b.String()
}

func loadLoc(tz string) *time.Location {
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.FixedZone("Asia/Dhaka", 6*3600)
}

func localTime(t time.Time, tz string) string {
	return t.In(loadLoc(tz)).Format("Mon 2 Jan, 15:04")
}

func clock(t time.Time, loc *time.Location) string { return t.In(loc).Format("15:04") }

// ---------- compact views (what the model sees; cards carry full objects) ----------

type serviceView struct {
	ID           uuid.UUID `json:"service_id"`
	Title        string    `json:"title"`
	Provider     string    `json:"provider"`
	ProviderID   uuid.UUID `json:"provider_id"`
	Category     string    `json:"category"`
	Price        string    `json:"price"`
	PriceType    string    `json:"price_type"`
	Duration     int       `json:"duration_minutes"`
	City         string    `json:"city"`
	Rating       float64   `json:"rating"`
	Reviews      int       `json:"review_count"`
	Verified     bool      `json:"provider_verified"`
	Reasons      []string  `json:"why_matched,omitempty"`
	Description  string    `json:"description,omitempty"`
	LocationType string    `json:"location_type"`
}

func viewOf(l catalog.Listing) serviceView {
	return serviceView{ID: l.ID, Title: l.Title, Provider: l.ProviderName, ProviderID: l.ProviderID, Category: l.CategoryName,
		Price: taka(l.PriceCents), PriceType: l.PriceType, Duration: l.DurationMinutes, City: l.City, Rating: round1(l.RatingAvg),
		Reviews: l.RatingCount, Verified: l.ProviderVerified, LocationType: l.LocationType}
}

type bookingView struct {
	ID        uuid.UUID `json:"booking_id"`
	Reference string    `json:"reference"`
	Service   string    `json:"service"`
	Provider  string    `json:"provider"`
	When      string    `json:"when"`
	Status    string    `json:"status"`
	Price     string    `json:"price"`
	Payment   string    `json:"payment_status,omitempty"`
	CanCancel bool      `json:"can_cancel"`
}

func bookingViewOf(b booking.Booking) bookingView {
	v := bookingView{ID: b.ID, Reference: b.Reference, Service: b.ServiceTitle, Provider: b.ProviderName,
		When: localTime(b.StartsAt, b.Timezone), Status: string(b.Status), Price: taka(b.PriceCents),
		CanCancel: slices.Contains(b.AllowedActions, booking.StatusCancelled)}
	if b.PaymentStatus != nil {
		v.Payment = *b.PaymentStatus
	}
	return v
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

// out is a tool result: the model sees View (via MarshalJSON); the UI gets the card.
type out struct {
	View any
}

func (o out) MarshalJSON() ([]byte, error) { return json.Marshal(o.View) }

// ---------- capabilities shared by both engines ----------

func (t *turn) searchServices(ctx context.Context, q, city, category string, maxPrice int64, minRating float64, limit int) ([]search.Result, search.Meta, error) {
	if limit <= 0 || limit > 8 {
		limit = 5
	}
	res, meta, err := t.s.d.Search.Search(ctx, &t.p, search.Params{Q: q, City: city, Category: category, MaxPriceCents: maxPrice,
		MinRating: minRating, Infer: true}, httpx.Pagination{Page: 1, PageSize: limit})
	if err != nil {
		return nil, meta, err
	}
	t.st.Services = t.st.Services[:0]
	listings := make([]catalog.Listing, 0, len(res))
	for _, r := range res {
		t.st.Services = append(t.st.Services, r.ID)
		listings = append(listings, r.Listing)
	}
	if len(res) == 1 {
		id := res[0].ID
		t.st.ServiceID = &id
	}
	if len(res) > 0 {
		t.card(Card{Type: "services", Data: res})
	}
	return res, meta, nil
}

func (t *turn) serviceDetails(ctx context.Context, id uuid.UUID) (*catalog.Listing, error) {
	l, err := t.s.d.Catalog.Get(ctx, &t.p, id.String())
	if err != nil {
		return nil, err
	}
	if l.Status != "active" {
		return nil, apperr.NotFound("service")
	}
	t.st.ServiceID = &l.ID
	t.card(Card{Type: "services", Data: []catalog.Listing{*l}})
	return l, nil
}

func (t *turn) searchProviders(ctx context.Context, q, city, category string, minRating float64) ([]provider.Profile, error) {
	list, _, err := t.s.d.Providers.List(ctx, provider.ListFilter{Query: q, City: city, Category: category, MinRating: minRating,
		Page: httpx.Pagination{Page: 1, PageSize: 5}})
	if err != nil {
		return nil, err
	}
	t.st.Providers = t.st.Providers[:0]
	for _, p := range list {
		t.st.Providers = append(t.st.Providers, p.ID)
	}
	if len(list) > 0 {
		t.card(Card{Type: "providers", Data: list})
	}
	return list, nil
}

func (t *turn) compare(ctx context.Context, ids []uuid.UUID) ([]provider.Profile, error) {
	list, err := t.s.d.Providers.Compare(ctx, ids)
	if err != nil {
		return nil, err
	}
	t.card(Card{Type: "comparison", Data: list})
	return list, nil
}

type availability struct {
	Listing  *catalog.Listing
	Day      *booking.DaySlots
	Next     []booking.DaySlots
	Filtered bool
}

// availability returns real slots for a date (optionally one part of the day).
// When the day is full it also returns the next dates that have slots.
func (t *turn) availability(ctx context.Context, serviceID uuid.UUID, date, dayPart string, emitCard bool) (*availability, error) {
	l, err := t.s.d.Catalog.Get(ctx, &t.p, serviceID.String())
	if err != nil {
		return nil, err
	}
	loc := loadLoc(l.ProviderTimezone)
	if date == "" {
		date = t.s.now().In(loc).Format("2006-01-02")
	}
	day, err := t.s.d.Bookings.AvailableSlots(ctx, serviceID, date)
	if err != nil {
		return nil, err
	}
	a := &availability{Listing: l, Day: day}
	if dayPart != "" {
		from, to := nlp.DayPartRange(dayPart)
		var kept []booking.Slot
		for _, sl := range day.Slots {
			h := sl.Start.In(loc).Hour()
			if h >= from && h < to {
				kept = append(kept, sl)
			}
		}
		filtered := *day
		filtered.Slots = kept
		if filtered.Slots == nil {
			filtered.Slots = []booking.Slot{}
		}
		a.Day, a.Filtered = &filtered, true
	}
	if len(a.Day.Slots) == 0 {
		d, _ := time.ParseInLocation("2006-01-02", date, loc)
		next, err := t.s.d.Bookings.NextAvailable(ctx, serviceID, d.AddDate(0, 0, 1), 14)
		if err != nil {
			return nil, err
		}
		a.Next = next
	}
	t.st.ServiceID = &l.ID
	t.st.Date = date
	if emitCard {
		shown := a.Day
		if len(shown.Slots) == 0 && len(a.Next) > 0 {
			shown = &a.Next[0]
		}
		t.slotsCard(l, shown.Date, shown.Timezone, shown.Slots, date)
	}
	return a, nil
}

// slotsCard shows slots and remembers them in the same order, so "the 2nd
// one" always means the second slot on the card the customer is looking at.
func (t *turn) slotsCard(l *catalog.Listing, date, tz string, slots []booking.Slot, requested string) {
	if slots == nil {
		slots = []booking.Slot{}
	}
	t.st.Slots = t.st.Slots[:0]
	for _, sl := range slots {
		t.st.Slots = append(t.st.Slots, sl.Start)
	}
	t.card(Card{Type: "slots", Data: map[string]any{"service_id": l.ID, "service_title": l.Title, "provider_name": l.ProviderName,
		"date": date, "timezone": tz, "slots": slots, "requested_date": requested}})
}

func (t *turn) findBooking(ctx context.Context, ref string, id uuid.UUID) (*booking.Booking, error) {
	if id == uuid.Nil && ref != "" {
		err := t.s.pool.QueryRow(ctx, `SELECT id FROM bookings WHERE reference = $1 AND customer_id = $2`, strings.ToUpper(ref), t.p.UserID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.NotFound("booking")
		}
		if err != nil {
			return nil, err
		}
	}
	if id == uuid.Nil {
		return nil, apperr.Invalid("booking_required", "Give a booking reference like SS-AB12CD.")
	}
	// booking.Get enforces that the caller is a participant.
	return t.s.d.Bookings.Get(ctx, t.p, id)
}

func (t *turn) bookingDetails(ctx context.Context, ref string, id uuid.UUID) (*booking.Booking, error) {
	b, err := t.findBooking(ctx, ref, id)
	if err != nil {
		return nil, err
	}
	t.st.Bookings = []uuid.UUID{b.ID}
	t.card(Card{Type: "booking", Data: b})
	return b, nil
}

func (t *turn) myBookings(ctx context.Context, scope string) ([]booking.Booking, error) {
	f := booking.ListFilter{Page: httpx.Pagination{Page: 1, PageSize: 10}}
	now := t.s.now()
	switch scope {
	case "past":
		f.Status = "completed,cancelled,expired,rejected"
	case "all":
	default:
		f.Status = "pending,accepted,confirmed,in_progress,disputed"
		from := now.Add(-12 * time.Hour)
		f.From = &from
	}
	list, _, err := t.s.d.Bookings.List(ctx, t.p, f)
	if err != nil {
		return nil, err
	}
	if scope == "" || scope == "upcoming" {
		sort.SliceStable(list, func(i, j int) bool { return list[i].StartsAt.Before(list[j].StartsAt) })
	}
	t.st.Bookings = t.st.Bookings[:0]
	for _, b := range list {
		t.st.Bookings = append(t.st.Bookings, b.ID)
	}
	t.card(Card{Type: "bookings", Data: list})
	return list, nil
}

func (t *turn) recommend(ctx context.Context, limit int) ([]catalog.Listing, []string, error) {
	if limit <= 0 || limit > 6 {
		limit = 4
	}
	items, _, err := t.s.d.Recs.ForUser(ctx, &t.p, limit)
	if err != nil {
		return nil, nil, err
	}
	var (
		listings []catalog.Listing
		reasons  []string
	)
	t.st.Services = t.st.Services[:0]
	for _, it := range items {
		listings = append(listings, it.Service)
		reasons = append(reasons, strings.Join(it.Reasons, "; "))
		t.st.Services = append(t.st.Services, it.Service.ID)
	}
	if len(items) > 0 {
		t.card(Card{Type: "services", Data: items})
	}
	return listings, reasons, nil
}

func (t *turn) knowledge(ctx context.Context, question string) (*rag.Answer, error) {
	a, err := t.s.d.Knowledge.Ask(ctx, &t.p.UserID, t.p.Role, question)
	if err != nil {
		return nil, err
	}
	if a.Found && len(a.Sources) > 0 {
		t.card(Card{Type: "citations", Data: a.Sources})
	}
	return a, nil
}

var errSlotGone = apperr.Conflict("slot_unavailable", "That time is not available. Check availability and choose one of the open slots.")

// proposeBooking verifies, deterministically, that the slot is open right now
// and records a pending action. Nothing is booked until the customer confirms.
func (t *turn) proposeBooking(ctx context.Context, serviceID uuid.UUID, start time.Time, notes, address string) (*Action, error) {
	l, err := t.s.d.Catalog.Get(ctx, &t.p, serviceID.String())
	if err != nil {
		return nil, err
	}
	loc := loadLoc(l.ProviderTimezone)
	day, err := t.s.d.Bookings.AvailableSlots(ctx, serviceID, start.In(loc).Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	ok := false
	for _, sl := range day.Slots {
		if sl.Start.Equal(start) {
			ok = true
			break
		}
	}
	if !ok {
		return nil, errSlotGone
	}
	notes, address = nlp.Truncate(notes, 1000), nlp.Truncate(address, 300)
	summary := fmt.Sprintf("Book %s with %s on %s (%s) — %s, %d min.", l.Title, l.ProviderName,
		start.In(loc).Format("Mon 2 Jan 2006, 15:04"), l.ProviderTimezone, taka(l.PriceCents), l.DurationMinutes)
	params := map[string]any{"service_id": l.ID.String(), "service_title": l.Title, "provider_name": l.ProviderName,
		"starts_at": start.UTC().Format(time.RFC3339), "timezone": l.ProviderTimezone, "price_cents": l.PriceCents,
		"duration_minutes": l.DurationMinutes, "customer_notes": notes, "address": address}
	t.st.Goal = ""
	return t.s.createAction(ctx, t, "create_booking", summary, params)
}

// proposeCancel checks the booking can be cancelled by this customer and
// previews the refund the policy will give; the cancellation happens on confirm.
func (t *turn) proposeCancel(ctx context.Context, b *booking.Booking, reason string) (*Action, error) {
	if !slices.Contains(b.AllowedActions, booking.StatusCancelled) {
		return nil, apperr.Conflict("invalid_transition", fmt.Sprintf("Booking %s is %s and can no longer be cancelled. If something went wrong, open a dispute from the booking page.", b.Reference, b.Status))
	}
	d := booking.CancellationRefund(b.Status, booking.ActorCustomer, b.StartsAt, t.s.now())
	refund := "no payment was taken, so there is nothing to refund"
	var refundCents int64
	if d.Percent > 0 {
		refundCents = booking.RefundAmount(b.PriceCents, d.Percent)
		refund = fmt.Sprintf("refund %d%% (%s)", d.Percent, taka(refundCents))
	}
	summary := fmt.Sprintf("Cancel %s — %s on %s. Policy: %s.", b.Reference, b.ServiceTitle, localTime(b.StartsAt, b.Timezone), refund)
	params := map[string]any{"booking_id": b.ID.String(), "reference": b.Reference, "service_title": b.ServiceTitle,
		"starts_at": b.StartsAt.UTC().Format(time.RFC3339), "refund_percent": d.Percent, "refund_cents": refundCents,
		"policy": d.Policy, "reason": nlp.Truncate(reason, 500)}
	t.st.Goal = ""
	return t.s.createAction(ctx, t, "cancel_booking", summary, params)
}

// ---------- LLM tool definitions ----------

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func strProp(desc string, maxLen int) map[string]any {
	return map[string]any{"type": "string", "description": desc, "maxLength": maxLen}
}

func (t *turn) tools() []agent.Tool {
	uuidProp := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc, "format": "uuid"}
	}
	return []agent.Tool{
		{Def: llm.ToolDef{Name: "search_services", Description: "Search active services by natural-language need, e.g. 'AC not cooling in Mirpur under 2000 taka'. Returns up to 5 services with price, rating and why they matched.",
			Parameters: obj(map[string]any{
				"query":          strProp("What the customer needs, in their words", 200),
				"city":           strProp("City filter, e.g. Dhaka", 60),
				"category":       strProp("Category slug if known, e.g. ac-repair", 60),
				"max_price_taka": map[string]any{"type": "integer", "minimum": 0, "maximum": 1000000, "description": "Maximum price in taka"},
				"min_rating":     map[string]any{"type": "number", "minimum": 0, "maximum": 5},
			}, "query")},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				res, meta, err := t.searchServices(ctx, agent.Str(a, "query"), agent.Str(a, "city"), agent.Str(a, "category"),
					int64(agent.Int(a, "max_price_taka", 0))*100, floatArg(a, "min_rating"), 5)
				if err != nil {
					return nil, err
				}
				views := make([]serviceView, 0, len(res))
				for _, r := range res {
					v := viewOf(r.Listing)
					if r.Relevance != nil {
						v.Reasons = r.Relevance.Reasons
					}
					views = append(views, v)
				}
				return out{View: map[string]any{"services": views, "total": meta.Total, "notice": meta.Notice}}, nil
			}},
		{Def: llm.ToolDef{Name: "get_service_details", Description: "Full details of one service (description, price, duration, provider).",
			Parameters: obj(map[string]any{"service_id": uuidProp("Service id from search results")}, "service_id")},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				id, _ := agent.UUID(a, "service_id")
				l, err := t.serviceDetails(ctx, id)
				if err != nil {
					return nil, err
				}
				v := viewOf(*l)
				v.Description = nlp.Truncate(l.Description, 600)
				return out{View: v}, nil
			}},
		{Def: llm.ToolDef{Name: "search_providers", Description: "Find verified service providers by name, city or category.",
			Parameters: obj(map[string]any{
				"query":      strProp("Name or keyword", 100),
				"city":       strProp("City", 60),
				"category":   strProp("Category slug", 60),
				"min_rating": map[string]any{"type": "number", "minimum": 0, "maximum": 5},
			})},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				list, err := t.searchProviders(ctx, agent.Str(a, "query"), agent.Str(a, "city"), agent.Str(a, "category"), floatArg(a, "min_rating"))
				if err != nil {
					return nil, err
				}
				return out{View: providerViews(list)}, nil
			}},
		{Def: llm.ToolDef{Name: "compare_providers", Description: "Compare 2 to 4 providers side by side (rating, reviews, completed jobs, experience, starting price).",
			Parameters: obj(map[string]any{"provider_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string", "format": "uuid"}, "description": "2-4 provider ids"}}, "provider_ids")},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				var ids []uuid.UUID
				for _, s := range agent.Strs(a, "provider_ids") {
					if id, err := uuid.Parse(s); err == nil {
						ids = append(ids, id)
					}
				}
				list, err := t.compare(ctx, ids)
				if err != nil {
					return nil, err
				}
				return out{View: providerViews(list)}, nil
			}},
		{Def: llm.ToolDef{Name: "check_availability", Description: "Real open time slots for a service on a date (provider's local time). Never state availability without calling this.",
			Parameters: obj(map[string]any{
				"service_id": uuidProp("Service id"),
				"date":       map[string]any{"type": "string", "format": "date", "description": "YYYY-MM-DD in the provider's time zone"},
				"day_part":   map[string]any{"type": "string", "enum": []any{"morning", "afternoon", "evening"}, "description": "Optional part of the day"},
			}, "service_id", "date")},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				id, _ := agent.UUID(a, "service_id")
				av, err := t.availability(ctx, id, agent.Str(a, "date"), agent.Str(a, "day_part"), true)
				if err != nil {
					return nil, err
				}
				return out{View: availabilityView(av)}, nil
			}},
		{Def: llm.ToolDef{Name: "get_booking_details", Description: "Details and status of one of the customer's bookings.",
			Parameters: obj(map[string]any{
				"reference":  map[string]any{"type": "string", "description": "Booking reference like SS-AB12CD", "maxLength": 12},
				"booking_id": uuidProp("Booking id"),
			})},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				id, _ := agent.UUID(a, "booking_id")
				b, err := t.bookingDetails(ctx, agent.Str(a, "reference"), id)
				if err != nil {
					return nil, err
				}
				return out{View: bookingViewOf(*b)}, nil
			}},
		{Def: llm.ToolDef{Name: "get_customer_bookings", Description: "The customer's own bookings.",
			Parameters: obj(map[string]any{"scope": map[string]any{"type": "string", "enum": []any{"upcoming", "past", "all"}}})},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				list, err := t.myBookings(ctx, agent.Str(a, "scope"))
				if err != nil {
					return nil, err
				}
				views := make([]bookingView, 0, len(list))
				for _, b := range list {
					views = append(views, bookingViewOf(b))
				}
				return out{View: views}, nil
			}},
		{Def: llm.ToolDef{Name: "get_service_recommendations", Description: "Personalised service recommendations with reasons.",
			Parameters: obj(map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 6}})},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				list, reasons, err := t.recommend(ctx, agent.Int(a, "limit", 4))
				if err != nil {
					return nil, err
				}
				views := make([]serviceView, 0, len(list))
				for i, l := range list {
					v := viewOf(l)
					v.Reasons = []string{reasons[i]}
					views = append(views, v)
				}
				return out{View: views}, nil
			}},
		{Def: llm.ToolDef{Name: "create_booking", Description: "PREPARE a booking request for an open slot returned by check_availability. This does NOT book: the customer must press Confirm on the card that appears.",
			Parameters: obj(map[string]any{
				"service_id":     uuidProp("Service id"),
				"starts_at":      map[string]any{"type": "string", "format": "date-time", "description": "Exact slot start (RFC 3339) from check_availability"},
				"customer_notes": strProp("Problem description for the provider", 1000),
				"address":        strProp("Service address if on-site", 300),
			}, "service_id", "starts_at")},
			Timeout: 10 * time.Second,
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				id, _ := agent.UUID(a, "service_id")
				start, err := time.Parse(time.RFC3339, agent.Str(a, "starts_at"))
				if err != nil {
					return nil, apperr.Invalid("invalid_time", "starts_at must be an RFC 3339 time from check_availability.")
				}
				act, err := t.proposeBooking(ctx, id, start, agent.Str(a, "customer_notes"), agent.Str(a, "address"))
				if err != nil {
					return nil, err
				}
				return out{View: map[string]any{"status": "awaiting_customer_confirmation", "summary": act.Summary,
					"expires_in_minutes": int(ActionTTL.Minutes())}}, nil
			}},
		{Def: llm.ToolDef{Name: "cancel_booking", Description: "PREPARE cancelling one of the customer's bookings and show the refund the policy gives. Does NOT cancel: the customer must press Confirm.",
			Parameters: obj(map[string]any{
				"reference":  map[string]any{"type": "string", "description": "Booking reference like SS-AB12CD", "maxLength": 12},
				"booking_id": uuidProp("Booking id"),
				"reason":     strProp("Why the customer is cancelling", 500),
			})},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				id, _ := agent.UUID(a, "booking_id")
				b, err := t.findBooking(ctx, agent.Str(a, "reference"), id)
				if err != nil {
					return nil, err
				}
				act, err := t.proposeCancel(ctx, b, agent.Str(a, "reason"))
				if err != nil {
					return nil, err
				}
				return out{View: map[string]any{"status": "awaiting_customer_confirmation", "summary": act.Summary}}, nil
			}},
		{Def: llm.ToolDef{Name: "search_knowledge", Description: "Look up ServiceSphere policies and help articles (cancellation, refunds, payments, fees, safety, accounts). Returns an answer with numbered citations, or found=false.",
			Parameters: obj(map[string]any{"question": strProp("The policy question", 300)}, "question")},
			Handler: func(ctx context.Context, a map[string]any) (any, error) {
				ans, err := t.knowledge(ctx, agent.Str(a, "question"))
				if err != nil {
					return nil, err
				}
				srcs := make([]string, 0, len(ans.Sources))
				for _, s := range ans.Sources {
					srcs = append(srcs, fmt.Sprintf("[%d] %s — %s", s.N, s.Title, s.Heading))
				}
				return out{View: map[string]any{"found": ans.Found, "answer": ans.Answer, "sources": srcs}}, nil
			}},
	}
}

func floatArg(a map[string]any, k string) float64 {
	f, _ := a[k].(float64)
	return f
}

func providerViews(list []provider.Profile) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		m := map[string]any{"provider_id": p.ID, "name": p.BusinessName, "city": p.City, "rating": round1(p.RatingAvg),
			"review_count": p.RatingCount, "completed_bookings": p.CompletedBookings, "years_experience": p.YearsExperience,
			"categories": p.Categories, "verified": p.VerificationStatus == "approved"}
		if p.MinPriceCents != nil {
			m["starting_price"] = taka(*p.MinPriceCents)
		}
		out = append(out, m)
	}
	return out
}

func availabilityView(a *availability) map[string]any {
	loc := loadLoc(a.Day.Timezone)
	times := make([]string, 0, len(a.Day.Slots))
	starts := make([]string, 0, len(a.Day.Slots))
	for _, sl := range a.Day.Slots {
		times = append(times, clock(sl.Start, loc))
		starts = append(starts, sl.Start.UTC().Format(time.RFC3339))
	}
	m := map[string]any{"service_id": a.Listing.ID, "service": a.Listing.Title, "date": a.Day.Date, "timezone": a.Day.Timezone,
		"open_times_local": times, "slot_starts_rfc3339": starts}
	if len(a.Day.Slots) == 0 {
		var next []map[string]any
		for _, d := range a.Next {
			var ts []string
			for _, sl := range d.Slots {
				ts = append(ts, clock(sl.Start, loc))
			}
			if len(ts) > 6 {
				ts = ts[:6]
			}
			next = append(next, map[string]any{"date": d.Date, "open_times_local": ts})
		}
		m["fully_booked"] = true
		m["next_available"] = next
	}
	return m
}
